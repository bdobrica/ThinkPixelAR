package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/authority/local"
	httpadapter "github.com/bdobrica/ThinkPixelAR/internal/adapters/http"
	kube "github.com/bdobrica/ThinkPixelAR/internal/adapters/kubernetes"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	kubeworkspace "github.com/bdobrica/ThinkPixelAR/internal/adapters/workspace/kubernetes"
	"github.com/bdobrica/ThinkPixelAR/internal/app/eventstream"
	executions "github.com/bdobrica/ThinkPixelAR/internal/app/execution"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	workspaces "github.com/bdobrica/ThinkPixelAR/internal/app/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/config"
	"github.com/bdobrica/ThinkPixelAR/internal/config/sessionruntimes"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/outbox"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	canonical "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const demoConfigEnv = "THINKPIXELAR_LOCAL_DEMO_CONFIG_FILE"

var errDemoConfig = errors.New("invalid or unqualified local demo configuration")

type demoConfig struct {
	Version                                                                    int
	NamespaceUID, RuntimeClass, RuntimeClassUID, StorageClass, StorageClassUID string
}

type workspaceScope struct{}

type demoWorker struct {
	tenant, owner  primitives.ID
	store          *postgres.Store
	catalog        *sessionruntimes.Catalog
	creator        *workspaces.EmptyCreator
	storage        kubeworkspace.StorageConfig
	workspaceBytes int64
	logger         *slog.Logger
}

func openDemo(ctx context.Context, path string, cfg config.Config, store *postgres.Store, db *sql.DB, catalog *sessionruntimes.Catalog, options *httpadapter.Options) (*demoWorker, error) {
	before, err := os.Stat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errDemoConfig
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errDemoConfig
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || info.Mode().Perm()&0022 != 0 || info.Size() > 32768 {
		return nil, errDemoConfig
	}
	var d demoConfig
	dec := json.NewDecoder(io.LimitReader(f, 32769))
	dec.DisallowUnknownFields()
	if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF || d.Version != 1 || d.NamespaceUID == "" || d.RuntimeClassUID == "" || d.StorageClassUID == "" || d.StorageClass != "local-path" {
		return nil, errDemoConfig
	}
	kc, err := config.LoadKubernetes(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	conn, err := kube.Connect(kc)
	if err != nil {
		return nil, err
	}
	registry, err := cfg.LocalSessions.Registry()
	if err != nil {
		return nil, err
	}
	var spec struct {
		Image   struct{ Reference string }
		Profile struct{ Name string } `json:"runtime_profile"`
	}
	if json.Unmarshal(cfg.LocalSessions.Manifest, &spec) != nil {
		return nil, errDemoConfig
	}
	profile, _, _, _, _, ok := registry.Lookup(spec.Profile.Name)
	if !ok || profile.IsolationClass != "microvm-strong" || profile.Storage.AccessMode != "single-writer" || profile.Storage.EncryptionRequired || profile.Storage.WorkspaceBytes < 16<<20 || !slices.Equal(profile.Platform.Architectures, []string{"arm64"}) {
		return nil, errDemoConfig
	}
	resolution, err := catalog.Resolve(cfg.LocalSessions.RuntimeID, profile.Name)
	if err != nil {
		return nil, err
	}
	tenant := primitives.ID(cfg.Authentication.TenantID)
	owner, err := primitives.NewID(options.Clock.Now())
	if err != nil {
		return nil, err
	}
	qualify := func(ctx context.Context) error {
		ns, e := conn.Client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}).Get(ctx, conn.Namespace, metav1.GetOptions{})
		if e != nil || string(ns.GetUID()) != d.NamespaceUID || ns.GetDeletionTimestamp() != nil || ns.GetLabels()["pod-security.kubernetes.io/enforce"] != "restricted" {
			return errDemoConfig
		}
		rc, e := conn.Client.Resource(schema.GroupVersionResource{Group: "node.k8s.io", Version: "v1", Resource: "runtimeclasses"}).Get(ctx, d.RuntimeClass, metav1.GetOptions{})
		if e != nil || string(rc.GetUID()) != d.RuntimeClassUID || rc.Object["handler"] != "kata-qemu-runtime-rs-ar331-bounded" || rc.GetDeletionTimestamp() != nil {
			return errDemoConfig
		}
		sc, e := conn.Client.Resource(schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}).Get(ctx, d.StorageClass, metav1.GetOptions{})
		if e != nil || string(sc.GetUID()) != d.StorageClassUID || sc.Object["provisioner"] != "rancher.io/local-path" || sc.Object["volumeBindingMode"] != "WaitForFirstConsumer" || sc.GetDeletionTimestamp() != nil {
			return errDemoConfig
		}
		return nil
	}
	if err = qualify(ctx); err != nil {
		return nil, err
	}
	store = store.ActiveTenantOnly()
	authority, err := local.New(local.Config{
		Mode: "local", Revision: resolution.PolicyDigest, DefaultProfile: profile.Name, Profiles: []string{profile.Name},
		DefaultDuration: 10 * time.Minute, MaximumDuration: 10 * time.Minute,
		CPU: profile.Resources.CPU.Limit, Memory: profile.Resources.Memory.Limit,
		EphemeralStorage: profile.Resources.EphemeralStorage.Limit, MaxProcesses: profile.Resources.MaxProcesses,
		WorkspaceBytes: profile.Storage.WorkspaceBytes, Networks: []string{profile.Network.Profile}, Architectures: profile.Platform.Architectures,
		Runtimes: []local.ApprovedRuntime{{Binding: resolution.Binding, Profiles: []string{profile.Name}}}, Tenants: []string{string(tenant)},
	}, registry, store, options.Clock, local.Observability{Logger: options.Logger, Metrics: options.Metrics})
	if err != nil {
		return nil, err
	}
	options.Authority = authority
	readAccess := func(_ context.Context, c executions.Caller, _ primitives.ID, _ primitives.ID) error {
		if c.TenantID != tenant {
			return executions.ErrNotFound
		}
		return nil
	}
	options.Executions, err = executions.NewLocalCreator(store, authority, options.Clock, func(ctx context.Context, c executions.Caller, sid primitives.ID, _ executions.CreateRequest) error {
		return readAccess(ctx, c, sid, "")
	})
	if err != nil {
		return nil, err
	}
	options.ExecutionReader, err = executions.NewReader(store, readAccess)
	if err != nil {
		return nil, err
	}
	eventAccess := func(ctx context.Context, c sessions.Caller, id primitives.ID, event *runtimeevent.Event) error {
		if event != nil && event.Classification() == runtimeevent.Confidential {
			switch event.Type() {
			case "assistant.message.delta", "assistant.message.completed":
			default:
				return eventstream.ErrNotFound
			}
		}
		return readAccess(ctx, c, id, "")
	}
	options.SessionEvents, err = eventstream.NewReader(store, options.Clock, eventAccess)
	if err != nil {
		return nil, err
	}
	options.ExecutionEvents, err = eventstream.NewExecutionReader(store, options.Clock, eventAccess, readAccess)
	if err != nil {
		return nil, err
	}

	storage := kubeworkspace.StorageConfig{Namespace: conn.Namespace, StorageClass: d.StorageClass, StorageProfile: profile.Implementation.StorageProfileRef}
	identity, _ := json.Marshal([]string{conn.Namespace, d.NamespaceUID, d.StorageClass, d.StorageClassUID, d.RuntimeClassUID, resolution.ImplementationDigest})
	storage.ConfigurationDigest = sandbox.Digest(identity)
	journal, err := postgres.NewWorkspaceStorage(db, func(ctx context.Context, cmd workspace.Command) error {
		request, ok := ctx.Value(workspaceScope{}).(workspace.CreateRequest)
		if !ok || request != cmd.Create || request.TenantID != tenant || (cmd.Kind != "create" && cmd.Kind != "initialize") {
			return workspace.ErrUnavailable
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	provider, err := kubeworkspace.NewProvider(conn.Client, journal, storage, func(ctx context.Context, _ kubeworkspace.StorageConfig) error { return qualify(ctx) })
	if err != nil {
		return nil, err
	}
	initializer, err := kubeworkspace.NewEmptyInitializer(provider, kubeworkspace.EmptyConfig{Image: spec.Image.Reference, RuntimeClass: d.RuntimeClass, UID: 65532, GID: 65532}, func(ctx context.Context, _ kubeworkspace.EmptyConfig) error { return qualify(ctx) })
	if err != nil {
		return nil, err
	}
	creator, err := workspaces.NewEmptyCreator(journal, provider, initializer)
	if err != nil {
		return nil, err
	}
	return &demoWorker{tenant, owner, store, catalog, creator, storage, profile.Storage.WorkspaceBytes, options.Logger}, nil
}

func (w *demoWorker) run(ctx context.Context) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			now := time.Now().UTC()
			work, cancel := context.WithTimeout(ctx, 30*time.Second)
			msg, err := w.store.ClaimDemoWork(work, w.tenant, w.owner, "session.provision.v1", now, now.Add(time.Minute))
			if err == nil && msg != nil {
				err = w.provision(work, msg)
			}
			cancel()
			if err != nil && ctx.Err() == nil {
				w.logger.Warn("local demo Workspace provisioning pending", "tenant_id", w.tenant)
				if msg != nil {
					retry, stop := context.WithTimeout(ctx, 5*time.Second)
					_ = w.store.RetryDemoWork(retry, msg, time.Now().UTC())
					stop()
				}
			}
		}
	}
}

func (w *demoWorker) provision(ctx context.Context, msg *outbox.Message) error {
	envelope := msg.Envelope()
	var i sessions.ProvisioningIntent
	if envelope.SchemaVersion != "1" || json.Unmarshal(envelope.Payload, &i) != nil || i.Request.Source != (sessions.Source{Kind: "empty"}) {
		return workspace.ErrIntegrity
	}
	r, err := w.catalog.Resolve(i.Request.RuntimeID, i.Request.ProfileID)
	if err != nil || r.Binding.RuntimeSpecDigest != i.RuntimeDigest || r.Binding.RuntimeProfileDigest != i.ProfileDigest || r.PolicyDigest != i.PolicyDigest || r.ImplementationDigest != i.ImplementationDigest {
		return workspace.ErrIntegrity
	}
	implementation, e := canonical.Transform(i.Implementation)
	qualification, q := canonical.Transform(i.Qualification)
	approvedQualification, a := canonical.Transform(r.Qualification)
	if e != nil || q != nil || a != nil || sandbox.Digest(implementation) != i.ImplementationDigest || sandbox.Digest(qualification) != sandbox.Digest(approvedQualification) {
		return workspace.ErrIntegrity
	}
	if err = w.store.CheckDemoWorkspace(ctx, msg.TenantID(), i); err != nil {
		return err
	}
	req := workspace.CreateRequest{TenantID: msg.TenantID(), SessionID: i.SessionID, WorkspaceID: i.WorkspaceID,
		Operation: workspace.Operation{ID: i.WorkspaceOperationID}, StorageProfile: w.storage.StorageProfile, ConfigurationDigest: w.storage.ConfigurationDigest,
		CapacityBytes: w.workspaceBytes, StateCapacityBytes: 16 << 20, AccessMode: "single-writer"}
	req.Operation.Digest = workspace.CreateDigest(req)
	ready, err := w.creator.Reconcile(context.WithValue(ctx, workspaceScope{}, req), req)
	if err != nil {
		return err
	}
	if !ready {
		return w.store.RetryDemoWork(ctx, msg, time.Now().UTC())
	}
	return w.store.PublishDemoReady(ctx, msg, i, req, time.Now().UTC())
}
