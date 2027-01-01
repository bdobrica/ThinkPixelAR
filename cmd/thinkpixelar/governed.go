package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/authority/thinkpixelag"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/llmgw"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/config/sessionruntimes"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeprofile"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type governedAuthorityConfig struct {
	Endpoint, ServerName, CA, Certificate, Key string
	WorkerID, SubjectID                        primitives.ID
	ToolCredentialDirectory                    string
	TGControlEndpoint                          string
	TGControlTokenFile                         string
	ToolDiagnostics                            bool
	MaxRunSeconds, ToolCalls                   uint64
}

type governedAuthority struct {
	config            governedAuthorityConfig
	worker            *thinkpixelag.Worker
	resolution        sessionruntimes.Resolution
	profile           runtimeprofile.Profile
	tenant            primitives.ID
	heartbeatInterval time.Duration
	mu                sync.Mutex
	runs              map[primitives.ID]*governedAuthorityRun
}

type governedAuthorityRun struct {
	owner               *governedAuthority
	grant               authority.Grant
	claim               thinkpixelag.Claim
	mutating            sync.Mutex
	lease               thinkpixelag.Lease
	activeUntil         atomic.Int64
	maxModelCostMicros  *uint64
	readToolDiagnostics func(context.Context, uint64) (*runtimeevent.ToolDiagnosticsReceipt, error)
	bound               *postgres.ExecutionMaterialization // Protected by the owner's mutex.
}

func openGovernedAuthority(c governedAuthorityConfig, resolution sessionruntimes.Resolution, profile runtimeprofile.Profile, tenant primitives.ID, requestTimeout, heartbeatInterval time.Duration) (*governedAuthority, error) {
	if _, err := primitives.ParseID(string(c.SubjectID)); err != nil || c.MaxRunSeconds == 0 {
		return nil, errRuntimeConfig
	}
	if c.ToolDiagnostics && (c.ToolCalls != 1 || c.TGControlEndpoint == "" || c.TGControlTokenFile == "") {
		return nil, errRuntimeConfig
	}
	if c.ToolCalls > 0 && c.TGControlEndpoint == "" {
		dir, dirErr := os.Lstat(c.ToolCredentialDirectory)
		if !filepath.IsAbs(c.ToolCredentialDirectory) || dirErr != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 {
			return nil, errRuntimeConfig
		}
	}
	read := func(path string, private bool) ([]byte, error) {
		stat, err := os.Lstat(path)
		if err != nil || !filepath.IsAbs(path) || !stat.Mode().IsRegular() || stat.Mode().Perm()&0022 != 0 || private && stat.Mode().Perm()&0077 != 0 || stat.Size() > 32768 {
			return nil, errRuntimeConfig
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, errRuntimeConfig
		}
		defer file.Close()
		opened, err := file.Stat()
		if err != nil || !os.SameFile(stat, opened) || opened.Mode().Perm() != stat.Mode().Perm() {
			return nil, errRuntimeConfig
		}
		raw, err := io.ReadAll(io.LimitReader(file, 32769))
		if err != nil || len(raw) > 32768 {
			clear(raw)
			return nil, errRuntimeConfig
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
		return nil, errRuntimeConfig
	}
	worker, err := thinkpixelag.NewWorkerWithTimeout(c.Endpoint, c.ServerName, c.WorkerID, ca, identity, requestTimeout)
	if err != nil {
		return nil, err
	}
	if heartbeatInterval <= 0 {
		heartbeatInterval = 10 * time.Second
	}
	return &governedAuthority{config: c, worker: worker, resolution: resolution, profile: profile, tenant: tenant, heartbeatInterval: heartbeatInterval, runs: make(map[primitives.ID]*governedAuthorityRun)}, nil
}

func (*governedAuthority) Identity() authority.Identity {
	return authority.Identity{Mode: "thinkpixelag", Issuer: "thinkpixelag"}
}

func (g *governedAuthority) admit(ctx context.Context, caller authority.Caller, req authority.Request, binding session.RuntimeBinding, run primitives.ID) (authority.Grant, error) {
	approved := g.resolution.Binding
	if g.config.ToolDiagnostics && req.ReplayRecordingDigest != "" {
		return authority.Grant{}, authority.ErrDenied
	}
	if req.ReplayRecordingDigest != "" && (g.config.ToolCalls != 1 || g.config.TGControlEndpoint == "" || g.config.TGControlTokenFile == "") {
		return authority.Grant{}, authority.ErrDenied
	}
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
	modelBudget, supported := g.executionLimits(claim.Envelope)
	if json.Unmarshal(binding.RuntimeSpec, &image) != nil || string(claim.AgentID) != binding.AgentID || claim.VersionDigest != binding.AgentVersionID || claim.Envelope.ImageDigest != image.Image.Digest || !supported || (req.ReplayRecordingDigest != "" || g.config.ToolDiagnostics) && modelBudget == nil {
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
		IssuedAt: issued, ExpiresAt: claim.Deadline, External: &authority.ExternalGrant{RunID: run, LeaseID: claim.LeaseID, WorkerID: claim.WorkerID, Fence: claim.Fence, VersionDigest: claim.VersionDigest, AdmissionEvidence: evidence, ReplayRecordingDigest: req.ReplayRecordingDigest}}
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
	state := &governedAuthorityRun{owner: g, grant: grant, claim: claim, lease: claim.Lease, maxModelCostMicros: modelBudget}
	state.activeUntil.Store(claim.ExpiresAt.UnixNano())
	g.runs[run] = state
	return grant, nil
}

func (g *governedAuthority) executionLimits(envelope thinkpixelag.Envelope) (*uint64, bool) {
	var constraints struct {
		Duration    uint64  `json:"max_execution_time_seconds"`
		Tools       *uint64 `json:"max_tool_calls"`
		ModelBudget *uint64 `json:"max_budget_usd_microunits"`
	}
	decoder := json.NewDecoder(bytes.NewReader(envelope.Constraints))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&constraints) != nil || decoder.Decode(new(any)) != io.EOF ||
		constraints.Duration == 0 || constraints.Duration > g.config.MaxRunSeconds || constraints.Tools == nil || *constraints.Tools != g.config.ToolCalls {
		return nil, false
	}
	tools := thinkpixelag.Resource{Name: "tool_calls", Unit: "tool_calls", Granted: strconv.FormatUint(*constraints.Tools, 10)}
	if constraints.ModelBudget == nil {
		return nil, *constraints.Tools > 0 && len(envelope.Resources) == 1 && envelope.Resources[0] == tools
	}
	budget := thinkpixelag.Resource{Name: "budget_usd_microunits", Unit: "budget_usd_microunits", Granted: strconv.FormatUint(*constraints.ModelBudget, 10)}
	return constraints.ModelBudget, *constraints.Tools <= 1 && llmgw.SupportsBudgetMicros(*constraints.ModelBudget) && len(envelope.Resources) == 2 &&
		slices.Contains(envelope.Resources, tools) && slices.Contains(envelope.Resources, budget)
}

func (g *governedAuthority) live(scope sandbox.Scope, reference, digest string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	run := g.runs[primitives.ID(reference)]
	return run != nil && run.bound != nil && run.bound.Scope == scope && run.bound.GrantDigest == digest && run.activeUntil.Load() > time.Now().UnixNano()
}

func (g *governedAuthority) bind(turn postgres.ExecutionMaterialization) (*governedAuthorityRun, error) {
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

func (r *governedAuthorityRun) start(ctx context.Context) error {
	r.mutating.Lock()
	defer r.mutating.Unlock()
	if r.lease.State == "RUNNING" && r.activeUntil.Load() > time.Now().UnixNano() {
		return nil
	}
	return r.advance(ctx, "start")
}

func (r *governedAuthorityRun) maintain(ctx context.Context, fail context.CancelCauseFunc) {
	interval := r.owner.heartbeatInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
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

func (r *governedAuthorityRun) advance(ctx context.Context, action string) error {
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

func (r *governedAuthorityRun) finish(ctx context.Context, success bool) error {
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

// toolCredential requests an Attempt-scoped bearer from a trusted external
// provisioner. AR never starts provisioning code or supplies its environment.
func (r *governedAuthorityRun) toolCredential(ctx context.Context) ([]byte, func() error, error) {
	c := r.owner.config
	if c.TGControlEndpoint != "" {
		return r.toolCredentialViaTG(ctx)
	}
	dir := filepath.Join(c.ToolCredentialDirectory, string(r.bound.Scope.AttemptID))
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, nil, errRuntimeConfig
	}
	retire := func() error { return os.RemoveAll(dir) }
	data, _ := json.Marshal(map[string]any{"run_id": r.claim.RunID, "attempt_id": r.bound.Scope.AttemptID, "tenant_id": r.owner.tenant,
		"subject_id": c.SubjectID, "agent_id": r.claim.AgentID, "version_digest": r.claim.VersionDigest, "worker_id": r.claim.WorkerID,
		"policy_version": r.claim.Envelope.PolicyVersion, "deadline_at": r.grant.ExpiresAt})
	staged := filepath.Join(dir, ".request")
	if err := os.WriteFile(staged, data, 0600); err != nil || os.Rename(staged, filepath.Join(dir, "request.json")) != nil {
		return nil, retire, errRuntimeConfig
	}
	tokenPath := filepath.Join(dir, "token")
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return nil, retire, ctx.Err()
		}
		_, err := os.Lstat(tokenPath)
		if err == nil {
			raw, err := readCheckpointObject(tokenPath, 128)
			if err != nil || !control.ValidMCPToken(raw) || os.Remove(tokenPath) != nil {
				clear(raw)
				return nil, retire, errRuntimeConfig
			}
			return raw, retire, nil
		}
		if !os.IsNotExist(err) {
			return nil, retire, errRuntimeConfig
		}
		select {
		case <-ctx.Done():
			return nil, retire, ctx.Err()
		case <-tick.C:
		}
	}
}

func (r *governedAuthorityRun) toolCredentialViaTG(ctx context.Context) ([]byte, func() error, error) {
	c := r.owner.config
	var authToken string
	if c.TGControlTokenFile != "" {
		raw, err := os.ReadFile(c.TGControlTokenFile)
		if err != nil {
			return nil, nil, errRuntimeConfig
		}
		authToken = strings.TrimSpace(string(raw))
	}
	binding := map[string]any{
		"tenant_id":     string(r.owner.tenant),
		"subject":       string(c.SubjectID),
		"agent_id":      string(r.claim.AgentID),
		"agent_version": r.claim.VersionDigest,
		"run_id":        string(r.claim.RunID),
		"workload_id":   string(r.claim.WorkerID),
		"expires_at":    r.grant.ExpiresAt.UTC(),
	}
	if digest := r.grant.External.ReplayRecordingDigest; digest != "" {
		binding["replay_recording_digest"] = digest
	}
	if c.ToolDiagnostics {
		binding["tool_diagnostics"] = true
		if !validToolDiagnosticsControl(c.TGControlEndpoint) || len(authToken) < 16 || len(authToken) > 1024 {
			return nil, nil, errRuntimeConfig
		}
	}
	payload, _ := json.Marshal(binding)
	endpoint := strings.TrimSuffix(c.TGControlEndpoint, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/v1/trusted/run-bindings", bytes.NewReader(payload))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if c.ToolDiagnostics {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		client.Transport = transport
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, nil, errRuntimeConfig
	}
	var out struct {
		Token   string        `json:"token"`
		RunID   primitives.ID `json:"run_id"`
		Expires time.Time     `json:"expires_at"`
		Version string        `json:"tool_diagnostics_version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out); err != nil || !control.ValidMCPToken([]byte(out.Token)) {
		return nil, nil, errRuntimeConfig
	}
	runID := string(r.claim.RunID)
	retire := func() error {
		defer client.CloseIdleConnections()
		delCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		delReq, err := http.NewRequestWithContext(delCtx, http.MethodDelete, endpoint+"/v1/trusted/run-bindings/"+runID, nil)
		if err != nil {
			return err
		}
		if authToken != "" {
			delReq.Header.Set("Authorization", "Bearer "+authToken)
		}
		delResp, err := client.Do(delReq)
		if err != nil {
			return err
		}
		_ = delResp.Body.Close()
		return nil
	}
	if c.ToolDiagnostics {
		if out.Version != "1.0.0" || out.RunID != r.claim.RunID || !out.Expires.Equal(r.grant.ExpiresAt) {
			return nil, retire, errRuntimeConfig
		}
		r.readToolDiagnostics = func(ctx context.Context, calls uint64) (*runtimeevent.ToolDiagnosticsReceipt, error) {
			return readToolDiagnostics(ctx, client, endpoint, authToken, r.claim.RunID, calls)
		}
	}
	return []byte(out.Token), retire, nil
}
