package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/app/agentd"
	checkpoints "github.com/bdobrica/ThinkPixelAR/internal/app/checkpoint"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	checkpointdomain "github.com/bdobrica/ThinkPixelAR/internal/domain/checkpoint"
	sessiondomain "github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	checkpointport "github.com/bdobrica/ThinkPixelAR/internal/ports/checkpoint"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	canonical "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

type checkpointConfig struct {
	Directory, SigningKeyFile string
}

type checkpointArchive struct {
	db           *sql.DB
	store        *postgres.Store
	config       checkpointConfig
	adapterBuild string
	signer       checkpointSigner
}

type checkpointSigner struct{ key ed25519.PrivateKey }

func (s checkpointSigner) String() string   { return "[checkpoint signing key]" }
func (s checkpointSigner) GoString() string { return s.String() }
func (s checkpointSigner) Identity() (string, string, ed25519.PublicKey) {
	public := s.key.Public().(ed25519.PublicKey)
	return "thinkpixelar-local", checkpoints.Digest(workspace.EvidenceDigest(public)), public
}
func (s checkpointSigner) Sign(ctx context.Context, data []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ed25519.Sign(s.key, data), nil
}

func openRuntimeCheckpoints(c checkpointConfig, arch string, db *sql.DB, store *postgres.Store) (*checkpointArchive, error) {
	adapterBuild, ok := codex.PinnedSHA256(arch)
	if !ok || !filepath.IsAbs(c.Directory) || !filepath.IsAbs(c.SigningKeyFile) {
		return nil, errRuntimeConfig
	}
	dir, err := os.Lstat(c.Directory)
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 {
		return nil, errRuntimeConfig
	}
	raw, err := readCheckpointObject(c.SigningKeyFile, 4096)
	if err != nil {
		return nil, errRuntimeConfig
	}
	defer clear(raw)
	block, remaining := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(remaining)) != 0 {
		return nil, errRuntimeConfig
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	clear(block.Bytes)
	private, ok := key.(ed25519.PrivateKey)
	if err != nil || !ok {
		return nil, errRuntimeConfig
	}
	return &checkpointArchive{db, store, c, adapterBuild, checkpointSigner{private}}, nil
}

// saveCheckpointObject creates an immutable object in an operator-only directory.
func saveCheckpointObject(path string, value []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
	if err != nil {
		return workspace.ErrUnavailable
	}
	_, err = f.Write(value)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return workspace.ErrUnavailable
	}
	return nil
}

func readCheckpointObject(path string, limit int64) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 || before.Size() > limit {
		return nil, workspace.ErrIntegrity
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, workspace.ErrIntegrity
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) {
		return nil, workspace.ErrIntegrity
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) != before.Size() {
		return nil, workspace.ErrIntegrity
	}
	return raw, nil
}

func syncCheckpointDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return workspace.ErrUnavailable
	}
	defer f.Close()
	return f.Sync()
}

// restorePin independently reopens the signed durable checkpoint under the
// current execution fences. Only digests and the exact thread enter bootstrap.
func (a *checkpointArchive) restorePin(ctx context.Context, w postgres.ExecutionMaterialization) (*agentd.RestorePin, error) {
	if a == nil || w.RestoreCheckpointID == "" || w.Scope.Generation != 2 || w.ArtifactDigest == "" {
		return nil, workspace.ErrConflict
	}
	dir := filepath.Join(a.config.Directory, string(w.RestoreCheckpointID))
	objects := map[string][]byte{}
	defer func() {
		for _, raw := range objects {
			clear(raw)
		}
	}()
	for _, name := range []string{"workspace", "restore", "rollout"} {
		var err error
		objects[name], err = readCheckpointObject(filepath.Join(dir, name), control.MaxCheckpointRollout)
		if err != nil {
			return nil, err
		}
	}
	var selected control.CheckpointRestore
	if json.Unmarshal(objects["restore"], &selected) != nil || len(selected.Rollout) != 0 ||
		workspace.EvidenceDigest(objects["workspace"]) != w.ArtifactDigest {
		return nil, workspace.ErrIntegrity
	}
	selected.Rollout = objects["rollout"]
	if _, err := selected.RestorePath("/workspace"); err != nil {
		return nil, workspace.ErrIntegrity
	}
	file, fileErr := workspace.ArtifactFilename(selected.WorkspaceFile)
	expected, expectedErr := workspace.ArtifactFilename(w.ArtifactFile)
	if fileErr != nil || expectedErr != nil || file != expected {
		return nil, workspace.ErrIntegrity
	}
	issuer, keyID, public := a.signer.Identity()
	tenant, sid, cid := w.Scope.TenantID, w.Scope.SessionID, w.RestoreCheckpointID
	// Older signed checkpoints keep their opaque reference. The trusted database
	// manifest and its signature must still validate against this exact reference.
	raw, err := readCheckpointObject(filepath.Join(dir, "manifest.json"), 256<<10)
	if err != nil {
		return nil, err
	}
	var index struct {
		Workspace checkpoints.WorkspaceManifest `json:"workspace"`
	}
	if json.Unmarshal(raw, &index) != nil || index.Workspace.Snapshot == "" {
		return nil, workspace.ErrIntegrity
	}
	ref := index.Workspace.Snapshot
	validator, err := checkpoints.NewRestoreValidator(checkpoints.RestoreChecks{
		Keys: func(_ context.Context, t primitives.ID, iss, key string, _ time.Time) (ed25519.PublicKey, error) {
			if t != tenant || issuer != iss || key != keyID {
				return nil, workspace.ErrIntegrity
			}
			return public, nil
		},
		Compatible: func(_ context.Context, r checkpoints.RuntimeManifest, v []checkpointport.VendorObject) error {
			if r.AdapterKind != "codex" || r.AdapterVersion != codex.Version || r.AdapterBuild != a.adapterBuild ||
				r.SpecDigest != checkpoints.Digest(w.Grant.Runtime.RuntimeSpecDigest) || r.ProfileDigest != checkpoints.Digest(w.Grant.Runtime.RuntimeProfileDigest) ||
				r.Protocol != (checkpointport.VersionedName{Name: "app-server", Version: "v2"}) ||
				r.StateFormat != (checkpointport.VersionedName{Name: "codex", Version: "v1"}) || len(v) != 2 || v[0].ID != "restore" || v[1].ID != "rollout" {
				return workspace.ErrIntegrity
			}
			return nil
		},
		Workspace: func(_ context.Context, t primitives.ID, m checkpoints.WorkspaceManifest) error {
			if t != tenant || m.Snapshot != ref || m.ID != w.Attachment.Scope.WorkspaceID || m.GenerationID != w.WorkspaceGenerationID ||
				m.Root != checkpoints.Digest(w.ArtifactDigest) {
				return workspace.ErrIntegrity
			}
			return nil
		},
		OpenVendor: func(_ context.Context, t primitives.ID, v checkpointport.VendorObject) (io.ReadCloser, error) {
			if t != tenant || (v.ID != "restore" && v.ID != "rollout") || v.Reference != ref+":"+v.ID ||
				v.Classification != "Confidential" || v.Role != "required" || v.Format != (checkpointport.VersionedName{Name: "codex", Version: "v1"}) {
				return nil, workspace.ErrIntegrity
			}
			return io.NopCloser(bytes.NewReader(objects[v.ID])), nil
		}, MaxVendorBytes: control.MaxCheckpointRollout + 4096})
	if err != nil {
		return nil, err
	}
	store, err := postgres.NewCheckpointRestores(a.db, func(_ context.Context, t, s, c primitives.ID) error {
		if t != tenant || s != sid || c != cid {
			return workspace.ErrIntegrity
		}
		return nil
	}, validator)
	if err != nil {
		return nil, err
	}
	if _, err = store.Validate(ctx, tenant, sid, cid); err != nil {
		return nil, err
	}
	return &agentd.RestorePin{ThreadID: selected.ThreadID, RolloutSHA256: selected.SHA256, WorkspaceDigest: w.ArtifactDigest}, nil
}

// publishAndSuspend consumes the already fenced and successfully reaped first
// turn's export. Both the terminal write and gateway retirement precede it.
func (a *checkpointArchive) publishAndSuspend(ctx context.Context, w postgres.ExecutionMaterialization, data control.CheckpointExport) error {
	b := w.Scope
	now := time.Now().UTC()
	ids := make([]primitives.ID, 4)
	for idx := range ids {
		id, err := primitives.NewID(now)
		if err != nil {
			return err
		}
		ids[idx] = id
	}
	checkpointID, generation, suspendID, resumeID := ids[0], ids[1], ids[2], ids[3]
	if workspace.EvidenceDigest(data.Workspace) != w.ArtifactDigest {
		return workspace.ErrIntegrity
	}
	if _, err := data.Codex.RestorePath("/workspace"); err != nil {
		return workspace.ErrIntegrity
	}
	dir := filepath.Join(a.config.Directory, string(checkpointID))
	if err := os.Mkdir(dir, 0700); err != nil {
		return workspace.ErrUnavailable
	}
	vendor := control.CheckpointRestore{RestoreState: data.Codex, WorkspaceFile: w.ArtifactFile}
	vendor.Rollout = nil
	meta, _ := json.Marshal(vendor)
	objects := map[string][]byte{"workspace": data.Workspace, "restore": meta, "rollout": data.Codex.Rollout}
	for _, name := range []string{"workspace", "restore", "rollout"} {
		if err := saveCheckpointObject(filepath.Join(dir, name), objects[name]); err != nil {
			return err
		}
	}
	if syncCheckpointDirectory(dir) != nil || syncCheckpointDirectory(a.config.Directory) != nil {
		return workspace.ErrUnavailable
	}
	verifyObjects := func() error {
		for name, expected := range objects {
			raw, err := readCheckpointObject(filepath.Join(dir, name), control.MaxCheckpointRollout)
			if err != nil || !bytes.Equal(raw, expected) {
				return workspace.ErrIntegrity
			}
		}
		return nil
	}
	boundary := workspace.CheckpointRequest{TenantID: b.TenantID, SessionID: b.SessionID, WorkspaceID: w.Attachment.Scope.WorkspaceID,
		Operation: workspace.Operation{ID: generation}, ParentID: w.WorkspaceGenerationID, ParentGeneration: int64(w.Attachment.Scope.WorkspaceGeneration),
		SessionGeneration: int64(b.Generation), ConfigurationDigest: w.Attachment.ConfigurationDigest}
	boundary.Operation.Digest = workspace.CheckpointDigest(boundary)
	reference := "ar-checkpoint:" + string(checkpointID)
	evidence, _ := json.Marshal(map[string]string{"provider": "ar-bounded-file-export", "execution_id": string(b.ExecutionID), "attempt_id": string(b.AttemptID),
		"sandbox_id": string(b.SandboxID), "consistency": "reaped-and-fenced", "model_credential": "revoked"})
	proof := workspace.CheckpointProof{SnapshotReference: reference, IntegrityAlgorithm: "sha-256", IntegrityRoot: w.ArtifactDigest,
		ManifestDigest: w.ArtifactDigest, LogicalBytes: int64(len(data.Workspace)), LogicalFiles: 1, Evidence: evidence}
	workspaces, err := postgres.NewWorkspaceCheckpoints(a.db, func(_ context.Context, action string, req workspace.CheckpointRequest) error {
		if req != boundary || (action != "prepare" && action != "publish") {
			return workspace.ErrInvalid
		}
		return nil
	}, func(_ context.Context, _ string, _ workspace.CheckpointRequest, _ postgres.CheckpointBoundary, _ workspace.CheckpointProof) error {
		return verifyObjects()
	})
	if err != nil {
		return err
	}
	if _, err = workspaces.Prepare(ctx, boundary); err != nil {
		return err
	}
	if _, err = workspaces.Publish(ctx, boundary, proof); err != nil {
		return err
	}
	var manifest struct {
		RuntimeID string `json:"runtime_id"`
	}
	if json.Unmarshal(w.Grant.Runtime.RuntimeSpec, &manifest) != nil || manifest.RuntimeID == "" {
		return workspace.ErrIntegrity
	}
	cp := checkpointport.Request{ID: checkpointID, Boundary: boundary, Binding: checkpointdomain.Binding{
		SessionID: b.SessionID, WorkspaceID: boundary.WorkspaceID, WorkspaceGenerationID: generation, WorkspaceGeneration: uint64(boundary.ParentGeneration + 1),
		OperationID: checkpointID, Purpose: checkpointdomain.PurposeCheckpoint,
		RuntimeSpecID: manifest.RuntimeID, RuntimeSpecDigest: checkpoints.Digest(w.Grant.Runtime.RuntimeSpecDigest),
		AdapterKind: "codex", AdapterVersion: codex.Version, AdapterBuildDigest: a.adapterBuild,
		ProtocolName: "app-server", ProtocolVersion: "v2", StateFormatName: "codex", StateFormatVersion: "v1",
		RuntimeProfileDigest: checkpoints.Digest(w.Grant.Runtime.RuntimeProfileDigest), RetentionDisposition: "retain"}}
	for _, name := range []string{"restore", "rollout"} {
		contentType := "application/json"
		if name == "rollout" {
			contentType = "application/x-ndjson"
		}
		raw := objects[name]
		cp.VendorState = append(cp.VendorState, checkpointport.VendorObject{ID: name, Reference: reference + ":" + name, MediaType: contentType,
			Format: checkpointport.VersionedName{Name: "codex", Version: "v1"}, Algorithm: "sha-256", Digest: checkpoints.Digest(workspace.EvidenceDigest(raw)),
			Size: int64(len(raw)), Classification: "Confidential", Role: "required"})
	}
	publisher, err := postgres.NewCheckpoints(a.db, func(_ context.Context, req checkpointport.Request) error {
		if req.Digest() != cp.Digest() {
			return workspace.ErrIntegrity
		}
		return nil
	}, func(_ context.Context, _ checkpointport.Request, src postgres.PublicationSource) error {
		if src.Proof.SnapshotReference != proof.SnapshotReference || src.Proof.IntegrityRoot != proof.IntegrityRoot {
			return workspace.ErrIntegrity
		}
		return verifyObjects()
	}, a.signer)
	if err != nil {
		return err
	}
	published, err := publisher.Publish(ctx, cp)
	if err != nil {
		return err
	}
	if err = saveCheckpointObject(filepath.Join(dir, "manifest.json"), published.Manifest); err != nil {
		return err
	}
	issuer, keyID, public := a.signer.Identity()
	validator, err := checkpoints.NewRestoreValidator(checkpoints.RestoreChecks{
		Keys: func(_ context.Context, tenant primitives.ID, iss, key string, _ time.Time) (ed25519.PublicKey, error) {
			if tenant != b.TenantID || iss != issuer || key != keyID {
				return nil, workspace.ErrIntegrity
			}
			return public, nil
		},
		Compatible: func(_ context.Context, runtime checkpoints.RuntimeManifest, vendors []checkpointport.VendorObject) error {
			if runtime.SpecDigest != cp.Binding.RuntimeSpecDigest || runtime.ProfileDigest != cp.Binding.RuntimeProfileDigest ||
				runtime.SpecID != cp.Binding.RuntimeSpecID || runtime.AdapterKind != cp.Binding.AdapterKind ||
				runtime.AdapterVersion != codex.Version || runtime.AdapterBuild != a.adapterBuild || len(vendors) != 2 ||
				vendors[0] != cp.VendorState[0] || vendors[1] != cp.VendorState[1] {
				return workspace.ErrIntegrity
			}
			return verifyObjects()
		},
		Workspace: func(_ context.Context, tenant primitives.ID, manifest checkpoints.WorkspaceManifest) error {
			if tenant != b.TenantID || manifest.ID != boundary.WorkspaceID || manifest.GenerationID != generation ||
				manifest.Snapshot != reference || manifest.Root != checkpoints.Digest(proof.ManifestDigest) {
				return workspace.ErrIntegrity
			}
			return verifyObjects()
		},
		OpenVendor: func(_ context.Context, tenant primitives.ID, object checkpointport.VendorObject) (io.ReadCloser, error) {
			if tenant != b.TenantID || object != cp.VendorState[0] && object != cp.VendorState[1] {
				return nil, workspace.ErrIntegrity
			}
			raw, err := readCheckpointObject(filepath.Join(dir, object.ID), control.MaxCheckpointRollout)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(bytes.NewReader(raw)), nil
		},
		MaxVendorBytes: control.MaxCheckpointRollout + 4096,
	})
	if err != nil {
		return err
	}
	var stateVersion int64
	if err = a.store.WithinTransaction(ctx, b.TenantID, func(ctx context.Context, r persistence.Repositories) error {
		s, err := r.Sessions().Get(ctx, b.SessionID)
		if err != nil {
			return err
		}
		if s.State() != sessiondomain.Idle || s.ExecutionGeneration() != b.Generation {
			return workspace.ErrConflict
		}
		stateVersion = int64(s.StateVersion())
		return nil
	}); err != nil {
		return err
	}
	caller := sessions.Caller{TenantID: b.TenantID, PrincipalDigest: w.Grant.PrincipalDigest}
	req := sessions.SuspendRequest{Caller: caller, SessionID: b.SessionID, OperationID: suspendID, CheckpointID: checkpointID, ExpectedVersion: stateVersion}
	suspender, err := postgres.NewSessionSuspends(a.db, func(_ context.Context, got sessions.SuspendRequest) error {
		if got != req {
			return workspace.ErrInvalid
		}
		return nil
	}, func(_ context.Context, _ sessions.SuspendRequest, locked postgres.SuspendBoundary) error {
		if locked.WorkspaceID != boundary.WorkspaceID || locked.GenerationID != generation || locked.ExecutionGeneration != int64(b.Generation) || len(locked.Sandboxes) != 1 ||
			locked.Sandboxes[0].Binding.Request.Scope != b || locked.Sandboxes[0].Current || locked.Sandboxes[0].Binding.ProviderReference == "" {
			return workspace.ErrIntegrity
		}
		return verifyObjects()
	}, validator)
	if err != nil {
		return err
	}
	// Export everything the operator resume command needs before terminalizing
	// suspend. It still requires its protected Kubernetes connection and pins.
	resume := sessions.ResumeRequest{Caller: caller, SessionID: b.SessionID, OperationID: resumeID, CheckpointID: checkpointID, ExpectedVersion: stateVersion + 1}
	runtime := w.Grant.Runtime
	runtime.RuntimeSpec, err = canonical.Transform(runtime.RuntimeSpec)
	if err != nil {
		return workspace.ErrIntegrity
	}
	runtime.RuntimeProfileSnapshot, err = canonical.Transform(runtime.RuntimeProfileSnapshot)
	if err != nil {
		return workspace.ErrIntegrity
	}
	meta, _ = json.Marshal(struct {
		Request                  sessions.ResumeRequest
		Binding                  sessiondomain.RuntimeBinding
		Manifest, PublicKey      []byte
		Issuer, KeyID, Directory string
	}{resume, runtime, published.Manifest, public, issuer, keyID, dir})
	if err = saveCheckpointObject(filepath.Join(dir, "resume-input.json"), meta); err != nil || syncCheckpointDirectory(dir) != nil {
		return workspace.ErrUnavailable
	}
	_, err = suspender.Suspend(ctx, req)
	return err
}
