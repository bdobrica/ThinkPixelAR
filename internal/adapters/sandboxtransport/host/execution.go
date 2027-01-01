package agentdhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	kube "github.com/bdobrica/ThinkPixelAR/internal/adapters/kubernetes"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/llmgw"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandbox/agentsandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/protocol"
	kubeworkspace "github.com/bdobrica/ThinkPixelAR/internal/adapters/workspace/kubernetes"
	"github.com/bdobrica/ThinkPixelAR/internal/app/agentd"
	"github.com/bdobrica/ThinkPixelAR/internal/app/agentdadmission"
	"github.com/bdobrica/ThinkPixelAR/internal/app/agentdbootstrap"
	"github.com/bdobrica/ThinkPixelAR/internal/app/agentdserver"
	"github.com/bdobrica/ThinkPixelAR/internal/app/reconciliation"
	"github.com/bdobrica/ThinkPixelAR/internal/config"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeprofile"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/harness"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	transport "github.com/bdobrica/ThinkPixelAR/internal/ports/sandboxtransport"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	networking "k8s.io/api/networking/v1"
)

// ExecutionConfig pins runtime destinations, network policy and model access.
type ExecutionConfig struct {
	Endpoint, ServerCA, AgentdBuildDigest                              string
	ModelEndpoint, ModelCAFile, GatewayAdminURL, GatewayAdminTokenFile string
	Model, MCPEndpoint                                                 string
	BudgetRoute                                                        *llmgw.BudgetRoute
	Template                                                           agentsandbox.CodingTemplateConfig
	NetworkPolicy                                                      *networking.NetworkPolicy
}

type executionRuntime struct {
	config     ExecutionConfig
	host       Config
	connection kube.Connection
	serverCA   []byte
	modelCA    string
	keys       *llmgw.Keys
	bootstrap  *agentdbootstrap.Service
	bindings   *postgres.SandboxBindings
	provider   *agentsandbox.KubernetesAgentSandboxProvider
	policy     *postgres.AgentdPolicy
	cleanup    *reconciliation.Compute

	settings config.RuntimeSettings

	mu     sync.Mutex
	active map[primitives.ID]*liveTurn
}

type liveTurn struct {
	binding               Binding
	record                func(context.Context, runtimeevent.Type, []byte) error
	sequence              uint64
	tail                  map[primitives.ID]string
	terminal              chan TurnResult
	started, ended        bool
	usage                 json.RawMessage
	export                *control.CheckpointExport
	artifactDigest        string
	allowWorkspaceChanges bool
	threadID              string
	start                 func(context.Context) error
}

type TurnResult struct {
	Completed, Stopped    bool
	Reason                string
	Usage                 *json.RawMessage
	ModelCostNanoUSD      *uint64
	ModelFallback         *runtimeevent.ModelFallbackReceipt
	ToolDiagnostics       *runtimeevent.ToolDiagnosticsReceipt
	ToolCalls             *uint64
	ReplayRecordingDigest string
	WorkspaceDigest       string
	Export                *control.CheckpointExport
}

func (l *executionRuntime) observeThread(f *agentdv1.Envelope) error {
	value, err := control.ThreadObservation(f)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.active[primitives.ID(f.Binding.SandboxBindingId)]
	if t == nil {
		return ErrHost
	}
	if t.binding.TenantID != primitives.ID(f.Binding.TenantId) || t.threadID != "" && t.threadID != value.ThreadID {
		return ErrHost
	}
	t.threadID = value.ThreadID
	return nil
}

func (l *executionRuntime) observeExport(ctx context.Context, f *agentdv1.Envelope) error {
	export, err := control.DecodeCheckpointExport(f)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.active[primitives.ID(f.Binding.SandboxBindingId)]
	if t == nil || t.binding.TenantID != primitives.ID(f.Binding.TenantId) || !t.ended || t.export != nil ||
		(!t.allowWorkspaceChanges && t.artifactDigest != sandbox.Digest(export.Workspace)) || t.threadID != export.Codex.ThreadID {
		return ErrHost
	}
	start := t.binding.Commands[0]
	for _, credential := range [][]byte{start.ModelKey, start.MCPToken} {
		if len(credential) > 0 && (bytes.Contains(export.Codex.Rollout, credential) || bytes.Contains(export.Workspace, credential)) {
			return ErrHost
		}
	}
	t.export = &export
	return nil
}

func newExecutionRuntime(c Config, conn kube.Connection, settings config.RuntimeSettings) (*executionRuntime, error) {
	d := *c.Execution
	if d.BudgetRoute != nil && (!d.BudgetRoute.Valid() || c.Mode != "thinkpixelag") {
		return nil, ErrHost
	}
	if d.NetworkPolicy == nil || d.NetworkPolicy.Namespace != conn.Namespace || d.Template.CapabilityDigest != c.CapabilityDigest ||
		d.Template.RuntimeClass != c.Substrate.RuntimeClass ||
		d.Template.ScratchStorageClass == "" || d.Template.TempBytes != c.Substrate.ScratchBytes ||
		d.Template.NodeSelector["kubernetes.io/hostname"] != c.Substrate.Node ||
		d.Template.NodeSelector["kubernetes.io/arch"] != c.Substrate.Architecture ||
		d.Template.UserID <= 0 || d.Template.GroupID <= 0 || d.Template.DNSServer == "" {
		return nil, ErrHost
	}
	ca, err := read(d.ServerCA, 32768, false)
	if err != nil {
		return nil, err
	}
	raw, err := read(d.GatewayAdminTokenFile, 4096, true)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	keys, err := llmgw.NewKeysWithConfig(d.GatewayAdminURL, d.Model, string(bytes.TrimSpace(raw)), settings.MintTimeout.Duration(), settings.RevokeTimeout.Duration(), settings.LLMGWRateLimitPerMinute)
	if err != nil {
		return nil, err
	}
	var modelCA []byte
	if d.ModelCAFile != "" {
		modelCA, err = read(d.ModelCAFile, 8192, false)
		if err != nil {
			return nil, err
		}
	}
	return &executionRuntime{config: d, host: c, connection: conn, serverCA: ca, modelCA: string(modelCA), keys: keys,
		settings: settings, active: map[primitives.ID]*liveTurn{}}, nil
}

func (l *executionRuntime) lookup(r sandbox.AcquireRequest) (Binding, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	turn := l.active[r.Scope.SandboxID]
	if turn == nil || turn.binding.TenantID != r.Scope.TenantID || turn.binding.RequestDigest != r.Operation.Digest {
		return Binding{}, false
	}
	return turn.binding, true
}

type waitForEvidence struct {
	lane *executionRuntime
	next *agentdadmission.Service
}

func (w waitForEvidence) Admit(ctx context.Context, p transport.Peer, proof []byte) (transport.Lease, error) {
	if len(proof) == 32 {
		id := p.Identity
		w.lane.mu.Lock()
		t := w.lane.active[id.SandboxID]
		isActive := t != nil && t.binding.TenantID == id.TenantID
		w.lane.mu.Unlock()
		if isActive {
			return w.next.AdmitWaitingForEvidence(ctx, p, proof)
		}
	}
	return w.next.Admit(ctx, p, proof)
}

func (l *executionRuntime) isAcquiring(r sandbox.AcquireRequest) bool {
	_, ok := l.lookup(r)
	return ok
}

func (l *executionRuntime) plan(id transport.Identity) ([]agentdserver.Command, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	turn := l.active[id.SandboxID]
	if turn == nil || turn.binding.TenantID != id.TenantID {
		return nil, ErrHost
	}
	plan := slices.Clone(turn.binding.Commands)
	for i := range plan {
		plan[i].Payload = bytes.Clone(plan[i].Payload)
		plan[i].ModelKey = bytes.Clone(plan[i].ModelKey)
		plan[i].MCPToken = bytes.Clone(plan[i].MCPToken)
	}
	return plan, nil
}

func (l *executionRuntime) startRun(ctx context.Context, id transport.Identity) error {
	l.mu.Lock()
	turn := l.active[id.SandboxID]
	l.mu.Unlock()
	if turn == nil || turn.binding.TenantID != id.TenantID || turn.start == nil {
		return ErrHost
	}
	return turn.start(ctx)
}

func (l *executionRuntime) observe(ctx context.Context, f *agentdv1.Envelope) error {
	event, err := control.DecodeTurnEvent(f)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b := f.Binding
	t := l.active[primitives.ID(b.SandboxBindingId)]
	if t == nil || t.binding.TenantID != primitives.ID(b.TenantId) || t.ended || event.Sequence != t.sequence+1 {
		return ErrHost
	}
	if !t.started && event.Type != harness.ExecutionStarted {
		return ErrHost
	}
	switch event.Type {
	case harness.ExecutionStarted:
		if t.started {
			return ErrHost
		}
		if err = t.record(ctx, "execution.started", event.Payload); err != nil {
			return err
		}
		t.started = true
	case harness.MessageDelta:
		var delta harness.MessageDeltaPayload
		_ = json.Unmarshal(event.Payload, &delta)
		start := t.binding.Commands[0]
		joined := t.tail[delta.MessageID] + delta.Text
		if bytes.Contains([]byte(joined), start.ModelKey) || len(start.MCPToken) > 0 && bytes.Contains([]byte(joined), start.MCPToken) {
			return ErrHost
		}
		if err = t.record(ctx, "assistant.message.delta", event.Payload); err != nil {
			return err
		}
		t.tail[delta.MessageID] = joined[max(0, len(joined)-max(len(start.ModelKey), len(start.MCPToken))+1):]
	case harness.MessageCompleted:
		if err = t.record(ctx, "assistant.message.completed", event.Payload); err != nil {
			return err
		}
	case harness.UsageObserved:
		t.usage = bytes.Clone(event.Payload)
	case harness.ExecutionCompletionObserved, harness.ExecutionFailureObserved:
		var outcome harness.ObservationPayload
		_ = json.Unmarshal(event.Payload, &outcome)
		t.ended = true
		var usage *json.RawMessage
		if len(t.usage) != 0 {
			usage = &t.usage
		}
		t.terminal <- TurnResult{Completed: outcome.ReasonCode == "completed", Reason: "CODEX_" + strings.ToUpper(outcome.ReasonCode), Usage: usage}
	}
	t.sequence = event.Sequence
	return nil
}

// RunTurn ties one authenticated START and EXECUTE to the reserved Attempt.
// The return value reports completion only after STOP was acknowledged and the
// model credential was retired. An uncertain command is never repeated.
func (h *Host) RunTurn(ctx context.Context, w postgres.ExecutionMaterialization, storageDigest string, export, observeWorkspace bool, restore *agentd.RestorePin, mcpToken []byte, maxModelCostMicros *uint64, beforeStart func(context.Context) error, record func(context.Context, runtimeevent.Type, []byte) error) (result TurnResult, err error) {
	l := h.execution
	result.Reason = "MATERIALIZATION_FAILED"
	if l == nil || record == nil || !slices.Contains(l.host.Tenants, w.Scope.TenantID) ||
		w.Grant.Profile.Network.Profile != "thinkpixel-only" ||
		!(w.Grant.Generation == 1 && restore == nil || w.Grant.Generation >= 2 && restore != nil && w.RestoreCheckpointID != "") {
		return result, ErrHost
	}
	if (l.host.Mode == "thinkpixelag") != (w.Grant.External != nil && beforeStart != nil) || len(mcpToken) != 0 && (l.config.MCPEndpoint == "" || !control.ValidMCPToken(mcpToken)) {
		return result, ErrHost
	}
	// The listener, scoped key, Codex process and Kubernetes shutdown time
	// all observe the same finite cutoff, inside the existing local grant.
	deadline := w.Grant.ExpiresAt
	if limit := time.Now().Add(l.settings.TurnTimeout.Duration()); deadline.After(limit) {
		deadline = limit
	}
	deadline = deadline.UTC().Truncate(time.Second)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	boundedTools := maxModelCostMicros != nil && len(mcpToken) != 0
	if maxModelCostMicros != nil {
		route := l.config.BudgetRoute
		if route == nil || (route.ToolName != "") != (boundedTools || observeWorkspace) ||
			observeWorkspace && route.ToolNamespace != "" {
			return result, ErrHost
		}
	}
	var recordingDigest string
	if w.Grant.External != nil {
		recordingDigest = w.Grant.External.ReplayRecordingDigest
	}
	if recordingDigest != "" && !boundedTools {
		return result, ErrHost
	}
	if observeWorkspace && (export || boundedTools || maxModelCostMicros == nil || w.Scope.Generation != 1 || w.ArtifactDigest == "" || w.ArtifactFile == "") {
		return result, ErrHost
	}
	if boundedTools {
		if export || w.Scope.Generation != 1 || w.ArtifactDigest == "" {
			return result, ErrHost
		}
		budget, err := newRunToolBudget(l.config.MCPEndpoint, l.modelCA, w.Grant.External.RunID, w.Grant.ExpiresAt, mcpToken)
		if err != nil {
			return result, err
		}
		if recordingDigest != "" {
			budget.recordingDigest = recordingDigest
			budget.url = strings.TrimSuffix(budget.url, "/v1") + "/v2"
		}
		check, stop := context.WithTimeout(ctx, l.settings.MCPRequestTimeout.Duration())
		_, err = budget.read(check, http.MethodGet)
		stop()
		if err != nil {
			result.Reason = "TOOL_BUDGET_UNAVAILABLE"
			return result, err
		}
		defer func() {
			retire, stop := context.WithTimeout(context.WithoutCancel(ctx), l.settings.FinalizeTimeout.Duration())
			defer stop()
			calls, retireErr := budget.read(retire, http.MethodPost)
			if retireErr != nil {
				result.Completed = false
				result.Reason = "TOOL_BUDGET_MEASUREMENT_UNCONFIRMED"
				err = retireErr
				return
			}
			result.ToolCalls = calls
			if recordingDigest != "" && result.ModelCostNanoUSD != nil {
				result.ReplayRecordingDigest = recordingDigest
				if budget.playbackStatus == "diverged" || budget.playbackStatus == "unconsumed" && result.Completed {
					result.Completed = false
					result.Reason = "REPLAY_DIVERGED"
				}
			}
		}()
	}
	observeWorkspace = observeWorkspace || boundedTools
	export = export || observeWorkspace
	template, err := agentsandbox.NewCodingTemplate(w.Grant.Runtime.RuntimeProfileSnapshot, l.config.Template,
		func(_ runtimeprofile.Profile, _ agentsandbox.CodingTemplateConfig) error {
			actual, err := l.provider.Capabilities(ctx)
			if err != nil || actual.Digest != l.host.CapabilityDigest {
				return ErrHost
			}
			return nil
		})
	if err != nil {
		return result, err
	}
	_, _, pd, _, impl := template.Resolution()
	if pd != w.Grant.ProfileDigest || impl != w.Grant.ImplementationDigest {
		return result, ErrHost
	}
	volumeResolver, err := kubeworkspace.NewAttachmentResolver(l.connection.Client, l.connection.Namespace,
		func(_ context.Context, a workspace.Attachment, _ runtimeprofile.Profile) error {
			if a.ConfigurationDigest != storageDigest {
				return ErrHost
			}
			return nil
		})
	if err != nil {
		return result, err
	}
	names, err := volumeResolver.Resolve(ctx, w.Attachment, w.Grant.Profile)
	if err != nil {
		return result, err
	}
	var manifest struct {
		Image      struct{ Reference string }
		Entrypoint struct{ Command []string }
	}
	if json.Unmarshal(w.Grant.Runtime.RuntimeSpec, &manifest) != nil ||
		!slices.Equal(manifest.Entrypoint.Command, []string{"/usr/local/bin/thinkpixel-agentd"}) {
		return result, ErrHost
	}
	ids := make([]primitives.ID, 6)
	for i := range ids {
		ids[i], err = primitives.NewID(time.Now())
		if err != nil {
			return result, err
		}
	}
	scope := w.Scope
	adapterHash, ok := codex.PinnedSHA256(l.host.Substrate.Architecture)
	if !ok {
		return result, ErrHost
	}
	r := sandbox.AcquireRequest{Scope: scope, Operation: sandbox.Operation{ID: string(ids[0])}, Deadline: deadline,
		Profile: w.Grant.Profile, ProfileDigest: pd, ImplementationDigest: impl,
		Runtime:            sandbox.Runtime{Image: manifest.Image.Reference, Entrypoint: manifest.Entrypoint.Command, Architecture: l.host.Substrate.Architecture},
		Workspace:          sandbox.Attachment{Reference: w.Attachment.Reference, MountPath: "/workspace"},
		BootstrapReference: "execution/" + string(scope.ExecutionID)}
	r.Operation.Digest, err = sandbox.RequestDigest(r)
	if err != nil {
		return result, err
	}
	if _, err = l.bindings.Reserve(ctx, r); err != nil {
		return result, err
	}
	challenge := make([]byte, 32)
	if _, err = rand.Read(challenge); err != nil {
		return result, err
	}
	caps := []string{control.Capability, "rotation.v1", control.ThreadCapability, control.TurnCapability, control.ModelCapability}
	c := agentd.Config{Version: 1, ControlDeadlineUnixMS: deadline.UnixMilli(), Endpoint: l.config.Endpoint, ServerName: l.host.ServerName, ModelEndpoint: l.config.ModelEndpoint, Model: l.config.Model, ModelCA: l.modelCA, CheckpointExport: export, Restore: restore,
		BuildDigest: l.config.AgentdBuildDigest, AdapterKind: codex.Kind, AdapterDigest: "sha256:" + adapterHash,
		Binding: &agentdv1.Binding{TenantId: string(scope.TenantID), SessionId: string(scope.SessionID), ExecutionId: string(scope.ExecutionID),
			AttemptId: string(scope.AttemptID), SandboxBindingId: string(scope.SandboxID), SessionGeneration: scope.Generation},
		Protocol: &agentdv1.VersionRange{Major: protocol.Major, MaximumMinor: protocol.Minor}, Limits: protocol.HardLimits(),
		Harness:      agentd.HarnessConfig{Argv: codex.Command(), WorkingDirectory: "/workspace", StartTimeoutMS: uint32(l.settings.HarnessStartTimeout.Duration().Milliseconds()), StopGraceMS: uint32(l.settings.HarnessStopGrace.Duration().Milliseconds()), KillWaitMS: uint32(l.settings.HarnessKillWait.Duration().Milliseconds())},
		Capabilities: caps, RequiredCapabilities: caps}
	if export || restore != nil {
		c.WorkspaceFile = w.ArtifactFile
	}
	if len(mcpToken) != 0 {
		c.MCPEndpoint = l.config.MCPEndpoint
		c.MCPRequestTimeoutMS = uint32(l.settings.MCPRequestTimeout.Duration().Milliseconds())
		c.MCPFramingTimeoutMS = uint32(l.settings.MCPFramingTimeout.Duration().Milliseconds())
		c.MCPSetupTimeoutMS = uint32(l.settings.MCPSetupTimeout.Duration().Milliseconds())
		caps = append(caps, control.MCPCapability)
		c.Capabilities, c.RequiredCapabilities = caps, caps
	}
	if err := c.Validate(); err != nil {
		return result, fmt.Errorf("agentd config validate: %w", err)
	}
	input := control.TurnInput{InputID: ids[1], Classification: runtimeevent.Confidential, Text: w.Input}
	if err := input.Validate(); err != nil {
		return result, fmt.Errorf("turn input validate: %w", err)
	}
	payload, _ := json.Marshal(input)
	defer clear(payload)
	cfgDigest, handle := agentd.ConfigurationDigest(c), string(ids[2])
	var key llmgw.Key
	if maxModelCostMicros == nil {
		key, err = l.keys.Mint(ctx, scope.TenantID, scope.ExecutionID, deadline)
	} else if l.config.BudgetRoute != nil {
		key, err = l.keys.MintBudgeted(ctx, scope.TenantID, scope.ExecutionID, deadline, *l.config.BudgetRoute, *maxModelCostMicros)
	} else {
		err = llmgw.ErrKeys
	}
	budgeted := maxModelCostMicros != nil && err == nil
	if key.ID != "" {
		defer func() {
			clear(key.Secret)
			revoke, stop := context.WithTimeout(context.Background(), l.settings.RevokeTimeout.Duration())
			defer stop()
			if budgeted {
				for range 3 {
					receipt, retireErr := l.keys.RetireBudgeted(revoke, key)
					if retireErr == nil {
						result.ModelCostNanoUSD = &receipt.MeasuredNanoUSD
						result.ModelFallback = receipt.Fallback
						return
					}
				}
				result.Completed = false
				result.Reason = "MODEL_BUDGET_MEASUREMENT_UNCONFIRMED"
				err = llmgw.ErrKeys
				return
			}
			for range 3 {
				if l.keys.Revoke(revoke, key.ID) == nil {
					return
				}
			}
			result.Completed = false
			result.Reason = "MODEL_KEY_REVOCATION_UNCONFIRMED"
			err = llmgw.ErrKeys
		}()
	}
	if err != nil {
		result.Reason = "MODEL_KEY_MINT_FAILED"
		return result, err
	}
	start, execute, stop := ids[3], ids[4], ids[5]
	authorityReference := string(w.Grant.ID)
	if w.Grant.External != nil {
		authorityReference = string(w.Grant.External.RunID)
	}
	startDigest := control.ModelStartDigest(cfgDigest, handle, key.Secret)
	if len(mcpToken) != 0 {
		credentials := append(bytes.Clone(key.Secret), mcpToken...)
		startDigest = control.MCPStartDigest(cfgDigest, handle, credentials)
		clear(credentials)
	}
	snapshot := postgres.AgentdMaterialization{Config: c, Challenge: challenge, GrantDigest: w.GrantDigest,
		AuthorityReference: authorityReference, Revision: l.host.Revision, RequestDigest: r.Operation.Digest, HarnessHandle: handle,
		HarnessNegotiationDigest: cfgDigest, ExecuteOperationID: string(execute), ExecuteDigest: control.TurnDigest(cfgDigest, handle, payload),
		ModelStartOperationID: string(start), ModelStartDigest: startDigest,
		Deadline: deadline, BootstrapDeadline: deadline}
	if export {
		snapshot.CheckpointStopOperationID = string(stop)
	}
	if err = l.policy.Register(ctx, snapshot); err != nil {
		return result, fmt.Errorf("policy register: %w", err)
	}
	plan := []agentdserver.Command{
		{Kind: agentdv1.Command_START, OperationID: string(start), ConfigurationDigest: cfgDigest, HarnessHandle: handle, Deadline: deadline, ModelKey: key.Secret, MCPToken: mcpToken},
		{Kind: agentdv1.Command_EXECUTE, OperationID: string(execute), ConfigurationDigest: cfgDigest, HarnessHandle: handle, Deadline: deadline, Payload: payload},
		{Kind: agentdv1.Command_STOP, OperationID: string(stop), ConfigurationDigest: cfgDigest, HarnessHandle: handle, Deadline: deadline, WaitForTurn: true},
	}
	t := &liveTurn{record: record, tail: map[primitives.ID]string{}, terminal: make(chan TurnResult, 1), artifactDigest: w.ArtifactDigest, allowWorkspaceChanges: observeWorkspace, start: beforeStart}
	defer func() {
		l.mu.Lock()
		delete(l.active, scope.SandboxID)
		l.mu.Unlock()
	}()
	configRaw, _ := json.Marshal(c)
	if err = l.bootstrap.Materialize(ctx, transport.Identity{TenantID: scope.TenantID, SandboxID: scope.SandboxID, AttemptID: scope.AttemptID},
		configRaw, l.serverCA, challenge, func(ctx context.Context, secret string) error {
			rendered, e := template.Render(r, agentsandbox.CodingVolumes{AttachmentReference: w.Attachment.Reference, BootstrapReference: r.BootstrapReference,
				WorkspaceClaim: names.WorkspaceClaim, StateClaim: names.StateClaim, BootstrapSecret: secret})
			if e != nil {
				return fmt.Errorf("template render: %w", e)
			}
			t.binding = Binding{TenantID: scope.TenantID, SandboxID: scope.SandboxID, RequestDigest: r.Operation.Digest,
				Blueprint: rendered.Spec.SandboxBlueprint, NetworkPolicy: l.config.NetworkPolicy, Commands: plan}
			l.mu.Lock()
			l.active[scope.SandboxID] = t
			l.mu.Unlock()
			acquired, e := l.provider.Acquire(ctx, r)
			if e != nil {
				return fmt.Errorf("provider acquire: %w", e)
			}
			return l.publishEvidenceRequest(r, acquired.ProviderReference)
		}); err != nil {
		return result, err
	}
	stopDigest := control.Digest(agentdv1.Command_STOP, cfgDigest, handle)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	result.Reason = "DISPATCH_UNCONFIRMED"
	for {
		select {
		case <-ctx.Done():
			if result.Completed {
				result.Completed = false
				result.Reason = "HARNESS_STOP_UNCONFIRMED"
			}
			return result, ctx.Err()
		case terminal := <-t.terminal:
			result = terminal
		case <-ticker.C:
			if result.Reason == "DISPATCH_UNCONFIRMED" {
				continue
			}
			outcome, e := l.policy.CommandOutcome(ctx, scope.TenantID, scope.SandboxID, stop, stopDigest)
			if e != nil && !errors.Is(e, transport.ErrCommandNotFound) {
				return result, e
			}
			if outcome == transport.DispatchUnknown {
				// The authenticated STOP failure has already been persisted.
				// Finalize and release this Sandbox without waiting for the grant
				// deadline or replaying a command with an ambiguous outcome.
				result.Completed = false
				result.Reason = "HARNESS_STOP_UNCONFIRMED"
				return result, ErrHost
			}
			if outcome == transport.DispatchAcknowledged {
				result.Stopped = true
				l.mu.Lock()
				result.Export = t.export
				l.mu.Unlock()
				if export && result.Export == nil {
					result.Completed = false
					result.Reason = "CHECKPOINT_EXPORT_UNCONFIRMED"
					return result, ErrHost
				}
				if observeWorkspace {
					result.WorkspaceDigest = sandbox.Digest(result.Export.Workspace)
					clear(result.Export.Workspace)
					clear(result.Export.Codex.Rollout)
					result.Export = nil
				}
				return result, nil
			}
		}
	}
}

// The external host collector reads only this credential-free binding. It
// independently observes the exact Pod before issuing a short-lived receipt.
func (l *executionRuntime) publishEvidenceRequest(r sandbox.AcquireRequest, ref string) error {
	path := l.host.EvidenceDirectory
	if path == "" {
		return nil
	}
	raw, err := json.Marshal(sandbox.Binding{Request: r, ProviderReference: ref})
	if err != nil || ref == "" {
		return ErrHost
	}
	f, err := os.CreateTemp(path, ".request-")
	if err != nil {
		return ErrHost
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil || os.Rename(f.Name(), filepath.Join(path, string(r.Scope.SandboxID)+".request.json")) != nil {
		return ErrHost
	}
	return nil
}

func (h *Host) ReconcileRelease(ctx context.Context, tenant, id primitives.ID) error {
	outcome, err := h.execution.cleanup.Reconcile(ctx, tenant, id)
	if err != nil || !outcome.Converged {
		return fmt.Errorf("%w: release pending", ErrHost)
	}
	return nil
}
