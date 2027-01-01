package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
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
	authorityport "github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	canonical "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

var errRuntimeConfig = errors.New("invalid or unqualified runtime configuration")

type runtimeConfig struct {
	Version int
	kubeworkspace.LocalQualification
	UserID, GroupID  int64
	Artifact         *kubeworkspace.InitialArtifact
	ObserveWorkspace bool
	Checkpoint       *checkpointConfig
	Governed         *governedAuthorityConfig
}

type workspaceScope struct{}

type runtimeWorker struct {
	tenant, owner    primitives.ID
	store            *postgres.Store
	catalog          *sessionruntimes.Catalog
	creator          *workspaces.EmptyCreator
	storage          kubeworkspace.StorageConfig
	workspaceBytes   int64
	logger           *slog.Logger
	authority        *local.Authority
	artifact         *kubeworkspace.InitialArtifact
	observeWorkspace bool
	checkpoints      *checkpointArchive
	governed         *governedAuthority
	settings         config.RuntimeSettings
}

func openRuntime(ctx context.Context, path string, cfg config.Config, store *postgres.Store, db *sql.DB, catalog *sessionruntimes.Catalog, options *httpadapter.Options) (*runtimeWorker, error) {
	before, err := os.Stat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errRuntimeConfig
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errRuntimeConfig
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || info.Mode().Perm()&0022 != 0 || info.Size() > 32768 {
		return nil, errRuntimeConfig
	}
	var d runtimeConfig
	dec := json.NewDecoder(io.LimitReader(f, 32769))
	dec.DisallowUnknownFields()
	if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF || d.Version != 1 || d.NamespaceUID == "" || d.RuntimeClass == "" || d.RuntimeClassUID == "" || d.RuntimeHandler == "" || d.StorageClass == "" || d.StorageClassUID == "" || d.StorageProvisioner == "" || d.UserID <= 0 || d.GroupID <= 0 {
		return nil, errRuntimeConfig
	}
	if d.Artifact != nil && d.Artifact.File == "" || d.ObserveWorkspace &&
		(d.Artifact == nil || d.Checkpoint != nil || d.Governed == nil || d.Governed.ToolCalls != 0) {
		return nil, errRuntimeConfig
	}
	kc, err := cfg.KubernetesConfig()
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
		return nil, errRuntimeConfig
	}
	profile, _, _, _, _, ok := registry.Lookup(spec.Profile.Name)
	if !ok || profile.IsolationClass != "microvm-strong" || profile.Storage.AccessMode != "single-writer" || profile.Storage.EncryptionRequired || profile.Storage.WorkspaceBytes < 16<<20 || len(profile.Platform.Architectures) != 1 || (profile.Platform.Architectures[0] != "amd64" && profile.Platform.Architectures[0] != "arm64") {
		return nil, errRuntimeConfig
	}
	if d.Governed != nil {
		catalog, err = catalog.ForThinkPixelAG("thinkpixelag")
		if err != nil {
			return nil, err
		}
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
		return kubeworkspace.VerifyLocalQualification(ctx, conn.Client, conn.Namespace, d.LocalQualification)
	}
	if err = qualify(ctx); err != nil {
		return nil, err
	}
	store = store.ActiveTenantOnly()
	var archive *checkpointArchive
	if d.Checkpoint != nil {
		if d.Artifact == nil {
			return nil, errRuntimeConfig
		}
		stager, err := kubeworkspace.NewStateStager(conn.Client, kubeworkspace.StateStagerConfig{
			Namespace:    conn.Namespace,
			Image:        spec.Image.Reference,
			RuntimeClass: d.RuntimeClass,
			UID:          d.UserID,
			GID:          d.GroupID,
		})
		if err != nil {
			return nil, err
		}
		archive, err = openRuntimeCheckpoints(*d.Checkpoint, profile.Platform.Architectures[0], db, store, stager)
		if err != nil {
			return nil, err
		}
	}
	if d.Artifact != nil || d.Governed != nil {
		var sources []sessions.Source
		if d.Artifact != nil {
			sources = []sessions.Source{{Kind: "artifact", Reference: d.Artifact.Reference, Digest: d.Artifact.Digest}}
		}
		options.Sessions, err = sessions.NewCreator(store, catalog, options.Clock,
			func(_ context.Context, c sessions.Caller, _ sessions.CreateRequest, _ primitives.ID) error {
				if c.TenantID != tenant {
					return sessions.ErrForbidden
				}
				return nil
			}, sources...)
		if err != nil {
			return nil, err
		}
	}
	readAccess := func(_ context.Context, c executions.Caller, _ primitives.ID, _ primitives.ID) error {
		if c.TenantID != tenant {
			return executions.ErrNotFound
		}
		return nil
	}
	createAccess := func(ctx context.Context, c executions.Caller, sid primitives.ID, _ executions.CreateRequest) error {
		return readAccess(ctx, c, sid, "")
	}
	var localAuthority *local.Authority
	var governed *governedAuthority
	if d.Governed != nil {
		governed, err = openGovernedAuthority(*d.Governed, resolution, profile, tenant, cfg.Runtime.AGRequestTimeout.Duration(), cfg.Runtime.AGHeartbeatInterval.Duration())
		if err != nil {
			return nil, err
		}
		options.Authority = governed
		options.Executions, err = executions.NewGovernedCreator(store, governed.admit, options.Clock, createAccess)
	} else {
		localAuthority, err = local.New(local.Config{
			Mode: "local", Revision: resolution.PolicyDigest, DefaultProfile: profile.Name, Profiles: []string{profile.Name},
			DefaultDuration: cfg.Runtime.LocalGrantDuration.Duration(), MaximumDuration: cfg.Runtime.LocalMaxGrantDuration.Duration(),
			CPU: profile.Resources.CPU.Limit, Memory: profile.Resources.Memory.Limit,
			EphemeralStorage: profile.Resources.EphemeralStorage.Limit, MaxProcesses: profile.Resources.MaxProcesses,
			WorkspaceBytes: profile.Storage.WorkspaceBytes, Networks: []string{profile.Network.Profile}, Architectures: profile.Platform.Architectures,
			Runtimes: []local.ApprovedRuntime{{Binding: resolution.Binding, Profiles: []string{profile.Name}}}, Tenants: []string{string(tenant)},
		}, registry, store, options.Clock, local.Observability{Logger: options.Logger, Metrics: options.Metrics})
		if err != nil {
			return nil, err
		}
		options.Authority = localAuthority
		options.Executions, err = executions.NewLocalCreator(store, runtimeAdmission{localAuthority}, options.Clock, createAccess)
	}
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
			case "assistant.message.delta", "assistant.message.completed", "workspace.generation_committed", "checkpoint.committed":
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
	initializer, err := kubeworkspace.NewEmptyInitializer(provider, kubeworkspace.EmptyConfig{Image: spec.Image.Reference, RuntimeClass: d.RuntimeClass, UID: d.UserID, GID: d.GroupID, Artifact: d.Artifact}, func(ctx context.Context, _ kubeworkspace.EmptyConfig) error { return qualify(ctx) })
	if err != nil {
		return nil, err
	}
	creator, err := workspaces.NewEmptyCreator(journal, provider, initializer)
	if err != nil {
		return nil, err
	}
	return &runtimeWorker{tenant: tenant, owner: owner, store: store, catalog: catalog, creator: creator, storage: storage, workspaceBytes: profile.Storage.WorkspaceBytes, logger: options.Logger, authority: localAuthority, artifact: d.Artifact, observeWorkspace: d.ObserveWorkspace, checkpoints: archive, governed: governed, settings: cfg.Runtime}, nil
}

type runtimeAdmission struct{ *local.Authority }

func (a runtimeAdmission) AdmitInTransaction(ctx context.Context, r persistence.Repositories, c authorityport.Caller, req authorityport.Request) (authorityport.Grant, error) {
	if err := postgres.CheckContinuation(ctx, r, req); err != nil {
		return authorityport.Grant{}, err
	}
	return a.Authority.AdmitInTransaction(ctx, r, c, req)
}

func (w *runtimeWorker) run(ctx context.Context) error {
	tick := time.NewTicker(w.settings.WorkPollInterval.Duration())
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			now := time.Now().UTC()
			work, cancel := context.WithTimeout(ctx, w.settings.ProvisionTimeout.Duration())
			msg, err := w.store.ClaimRuntimeWork(work, w.tenant, w.owner, "session.provision.v1", now, now.Add(w.settings.ProvisionTimeout.Duration()+time.Minute))
			if err == nil && msg != nil {
				err = w.provision(work, msg)
			}
			cancel()
			if err != nil && ctx.Err() == nil {
				w.logger.Warn("runtime Workspace provisioning pending", "tenant_id", w.tenant)
				if msg != nil {
					retry, stop := context.WithTimeout(ctx, w.settings.StorageTimeout.Duration())
					_ = w.store.RetryRuntimeWork(retry, msg, time.Now().UTC())
					stop()
				}
			}
		}
	}
}

func (w *runtimeWorker) provision(ctx context.Context, msg *outbox.Message) error {
	envelope := msg.Envelope()
	var i sessions.ProvisioningIntent
	if envelope.SchemaVersion != "1" || json.Unmarshal(envelope.Payload, &i) != nil {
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
	if err = w.store.CheckProvisioningWorkspace(ctx, msg.TenantID(), i, r.Binding); err != nil {
		return err
	}
	req := workspace.CreateRequest{TenantID: msg.TenantID(), SessionID: i.SessionID, WorkspaceID: i.WorkspaceID,
		Operation: workspace.Operation{ID: i.WorkspaceOperationID}, StorageProfile: w.storage.StorageProfile, ConfigurationDigest: w.storage.ConfigurationDigest,
		CapacityBytes: w.workspaceBytes, StateCapacityBytes: 16 << 20, AccessMode: "single-writer"}
	if i.Request.Source != (sessions.Source{Kind: "empty"}) {
		a := w.artifact
		if a == nil || i.Request.Source != (sessions.Source{Kind: "artifact", Reference: a.Reference, Digest: a.Digest}) {
			return workspace.ErrIntegrity
		}
		req.ArtifactReference, req.ArtifactDigest, req.ArtifactBytes, req.ArtifactFile = a.Reference, a.Digest, a.Bytes, a.File
	}
	req.Operation.Digest = workspace.CreateDigest(req)
	ready, err := w.creator.Reconcile(context.WithValue(ctx, workspaceScope{}, req), req)
	if err != nil {
		return err
	}
	if !ready {
		return w.store.RetryRuntimeWork(ctx, msg, time.Now().UTC())
	}
	return w.store.PublishWorkspaceReady(ctx, msg, i, r.Binding, req, time.Now().UTC())
}
