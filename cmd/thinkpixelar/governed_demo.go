package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/authority/thinkpixelag"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/config/sessionruntimes"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeprofile"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type governedDemoConfig struct {
	Endpoint, ServerName, CA, Certificate, Key string
	WorkerID, SubjectID                        primitives.ID
	MCPHook                                    string
	MaxRunSeconds, ToolCalls                   uint64
}

type governedDemo struct {
	config     governedDemoConfig
	worker     *thinkpixelag.Worker
	resolution sessionruntimes.Resolution
	profile    runtimeprofile.Profile
	tenant     primitives.ID
	mu         sync.Mutex
	runs       map[primitives.ID]*governedDemoRun
}

type governedDemoRun struct {
	owner       *governedDemo
	grant       authority.Grant
	claim       thinkpixelag.Claim
	mutating    sync.Mutex
	lease       thinkpixelag.Lease
	activeUntil atomic.Int64
	bound       *postgres.DemoExecution // Protected by the owner's mutex.
}

func openGovernedDemo(c governedDemoConfig, resolution sessionruntimes.Resolution, profile runtimeprofile.Profile, tenant primitives.ID) (*governedDemo, error) {
	if _, err := primitives.ParseID(string(c.SubjectID)); err != nil || !filepath.IsAbs(c.MCPHook) || c.MaxRunSeconds == 0 || c.ToolCalls == 0 {
		return nil, errDemoConfig
	}
	read := func(path string, private bool) ([]byte, error) {
		stat, err := os.Lstat(path)
		if err != nil || !filepath.IsAbs(path) || !stat.Mode().IsRegular() || stat.Mode().Perm()&0022 != 0 || private && stat.Mode().Perm()&0077 != 0 || stat.Size() > 32768 {
			return nil, errDemoConfig
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, errDemoConfig
		}
		defer file.Close()
		opened, err := file.Stat()
		if err != nil || !os.SameFile(stat, opened) || opened.Mode().Perm() != stat.Mode().Perm() {
			return nil, errDemoConfig
		}
		raw, err := io.ReadAll(io.LimitReader(file, 32769))
		if err != nil || len(raw) > 32768 {
			clear(raw)
			return nil, errDemoConfig
		}
		return raw, nil
	}
	ca, err := read(c.CA, false)
	if err != nil {
		return nil, err
	}
	cert, err := read(c.Certificate, false)
	if err != nil {
		return nil, err
	}
	key, err := read(c.Key, true)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	identity, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, errDemoConfig
	}
	worker, err := thinkpixelag.NewWorker(c.Endpoint, c.ServerName, c.WorkerID, ca, identity)
	if err != nil {
		return nil, err
	}
	return &governedDemo{config: c, worker: worker, resolution: resolution, profile: profile, tenant: tenant, runs: make(map[primitives.ID]*governedDemoRun)}, nil
}

func (*governedDemo) Identity() authority.Identity {
	return authority.Identity{Mode: "thinkpixelag", Issuer: "thinkpixelag"}
}

func (g *governedDemo) admit(ctx context.Context, caller authority.Caller, req authority.Request, binding session.RuntimeBinding, run primitives.ID) (authority.Grant, error) {
	approved := g.resolution.Binding
	if caller.TenantID != g.tenant || binding.AuthorityMode != approved.AuthorityMode || binding.AuthorityNamespace != approved.AuthorityNamespace ||
		binding.AgentID != approved.AgentID || binding.AgentVersionID != approved.AgentVersionID || binding.RuntimeSpecDigest != approved.RuntimeSpecDigest || binding.RuntimeProfileDigest != approved.RuntimeProfileDigest {
		return authority.Grant{}, authority.ErrDenied
	}
	claimKey := strings.TrimPrefix(sandbox.Digest([]byte("ag-claim/v1/"+string(run)+"/"+string(req.SessionID)+"/"+req.RequestDigest)), "sha256:")
	claim, err := g.worker.Claim(ctx, run, claimKey)
	if err != nil {
		return authority.Grant{}, err
	}
	var image struct {
		Image struct{ Digest string }
	}
	if json.Unmarshal(binding.RuntimeSpec, &image) != nil || string(claim.AgentID) != binding.AgentID || claim.VersionDigest != binding.AgentVersionID || claim.Envelope.ImageDigest != image.Image.Digest || !g.supportedEnvelope(claim.Envelope) {
		return authority.Grant{}, authority.ErrDenied
	}
	issued := time.Now().UTC()
	if !claim.Deadline.After(issued) {
		return authority.Grant{}, authority.ErrDenied
	}
	evidence, err := json.Marshal(claim.Envelope)
	if err != nil {
		return authority.Grant{}, authority.ErrUnavailable
	}
	grant := authority.Grant{ID: claim.Envelope.ID, Mode: "thinkpixelag", Issuer: binding.AuthorityNamespace, PolicyDigest: claim.Envelope.PolicyDigest, Reason: "AG_RUN_CLAIMED",
		TenantID: caller.TenantID, PrincipalDigest: caller.PrincipalDigest, SessionID: req.SessionID, SessionVersion: req.SessionVersion, Generation: req.Generation, RequestDigest: req.RequestDigest,
		Runtime: binding, Profile: g.profile, ProfileDigest: binding.RuntimeProfileDigest, ImplementationDigest: g.resolution.ImplementationDigest, Implementation: g.resolution.Implementation,
		IssuedAt: issued, ExpiresAt: claim.Deadline, External: &authority.ExternalGrant{RunID: run, LeaseID: claim.LeaseID, WorkerID: claim.WorkerID, Fence: claim.Fence, VersionDigest: claim.VersionDigest, AdmissionEvidence: evidence}}
	g.mu.Lock()
	defer g.mu.Unlock()
	if original := g.runs[run]; original != nil {
		if original.grant.RequestDigest != req.RequestDigest || original.grant.SessionID != req.SessionID || original.grant.External.LeaseID != claim.LeaseID {
			return authority.Grant{}, authority.ErrConflict
		}
		return original.grant, nil
	}
	for id, state := range g.runs {
		if !state.grant.ExpiresAt.After(issued) {
			delete(g.runs, id)
		}
	}
	if len(g.runs) >= 32 {
		return authority.Grant{}, authority.ErrUnavailable
	}
	state := &governedDemoRun{owner: g, grant: grant, claim: claim, lease: claim.Lease}
	state.activeUntil.Store(claim.ExpiresAt.UnixNano())
	g.runs[run] = state
	return grant, nil
}

func (g *governedDemo) supportedEnvelope(envelope thinkpixelag.Envelope) bool {
	var constraints struct {
		Duration uint64 `json:"max_execution_time_seconds"`
		Tools    uint64 `json:"max_tool_calls"`
	}
	decoder := json.NewDecoder(bytes.NewReader(envelope.Constraints))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&constraints) != nil || constraints.Duration == 0 || constraints.Duration > g.config.MaxRunSeconds || constraints.Tools != g.config.ToolCalls || len(envelope.Resources) != 1 {
		return false
	}
	return envelope.Resources[0] == (thinkpixelag.Resource{Name: "tool_calls", Unit: "tool_calls", Granted: strconv.FormatUint(constraints.Tools, 10)})
}

func (g *governedDemo) live(scope sandbox.Scope, reference, digest string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	run := g.runs[primitives.ID(reference)]
	return run != nil && run.bound != nil && run.bound.Scope == scope && run.bound.GrantDigest == digest && run.activeUntil.Load() > time.Now().UnixNano()
}

func (g *governedDemo) bind(turn postgres.DemoExecution) (*governedDemoRun, error) {
	if turn.Grant.External == nil {
		return nil, authority.ErrDenied
	}
	x := turn.Grant.External
	g.mu.Lock()
	defer g.mu.Unlock()
	run := g.runs[x.RunID]
	if run == nil || run.bound != nil || run.activeUntil.Load() <= time.Now().UnixNano() || run.grant.ID != turn.Grant.ID || run.grant.RequestDigest != turn.Grant.RequestDigest || run.claim.LeaseID != x.LeaseID || run.claim.Fence != x.Fence || run.claim.WorkerID != x.WorkerID {
		return nil, authority.ErrDenied
	}
	run.bound = &turn
	return run, nil
}

func (r *governedDemoRun) start(ctx context.Context) error {
	r.mutating.Lock()
	defer r.mutating.Unlock()
	if r.lease.State == "RUNNING" && r.activeUntil.Load() > time.Now().UnixNano() {
		return nil
	}
	return r.advance(ctx, "start")
}

func (r *governedDemoRun) maintain(ctx context.Context, fail context.CancelCauseFunc) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		r.mutating.Lock()
		err := r.advance(ctx, "heartbeat")
		r.mutating.Unlock()
		if err != nil {
			fail(err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *governedDemoRun) advance(ctx context.Context, action string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	key, err := primitives.NewID(time.Now())
	if err != nil || r.activeUntil.Load() <= time.Now().UnixNano() {
		return authority.ErrDenied
	}
	ctx, cancel := context.WithDeadline(ctx, r.lease.ExpiresAt)
	defer cancel()
	var next thinkpixelag.Lease
	if action == "start" {
		next, err = r.owner.worker.Start(ctx, r.lease, string(key))
	} else {
		next, err = r.owner.worker.Heartbeat(ctx, r.lease, string(key))
	}
	if err != nil {
		r.activeUntil.Store(0)
		return err
	}
	if next.ExpiresAt.After(r.grant.ExpiresAt) {
		r.activeUntil.Store(0)
		return authority.ErrDenied
	}
	r.lease = next
	r.activeUntil.Store(next.ExpiresAt.UnixNano())
	return nil
}

func (r *governedDemoRun) finish(ctx context.Context, success bool) error {
	r.mutating.Lock()
	defer r.mutating.Unlock()
	r.activeUntil.Store(0)
	key, err := primitives.NewID(time.Now())
	if err != nil {
		return authority.ErrUnavailable
	}
	ctx, cancel := context.WithDeadline(ctx, r.lease.ExpiresAt)
	defer cancel()
	_, err = r.owner.worker.Finish(ctx, r.lease, success, string(key))
	return err
}

func (r *governedDemoRun) mcp(ctx context.Context, cleanup bool) ([]byte, error) {
	c := r.owner.config
	var args []string
	if cleanup {
		args = append(args, "--cleanup")
	}
	cmd := exec.CommandContext(ctx, c.MCPHook, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME")}
	data, _ := json.Marshal(map[string]any{"run_id": r.claim.RunID, "attempt_id": r.bound.Scope.AttemptID, "tenant_id": r.owner.tenant,
		"subject_id": c.SubjectID, "agent_id": r.claim.AgentID, "version_digest": r.claim.VersionDigest, "worker_id": r.claim.WorkerID,
		"policy_version": r.claim.Envelope.PolicyVersion, "deadline_at": r.grant.ExpiresAt})
	cmd.Stdin = bytes.NewReader(data)
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, errDemoConfig
	}
	raw, readErr := io.ReadAll(io.LimitReader(stdout, 129))
	_ = stdout.Close()
	err = cmd.Wait()
	if readErr != nil || err != nil || len(raw) > 128 {
		clear(raw)
		return nil, errDemoConfig
	}
	if cleanup {
		clear(raw)
		return nil, nil
	}
	token := bytes.TrimSpace(raw)
	if !control.ValidMCPToken(token) {
		clear(raw)
		return nil, errDemoConfig
	}
	result := bytes.Clone(token)
	clear(raw)
	return result, nil
}
