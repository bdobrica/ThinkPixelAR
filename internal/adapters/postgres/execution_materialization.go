package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	executions "github.com/bdobrica/ThinkPixelAR/internal/app/execution"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/attempt"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/cleanup"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/execution"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/outbox"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	canonical "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

type ExecutionMaterialization struct {
	Grant                 authority.Grant
	Scope                 sandbox.Scope
	Input                 string
	GrantDigest           string
	Attachment            workspace.Attachment
	ArtifactDigest        string
	ArtifactFile          string
	WorkspaceGenerationID primitives.ID
	RestoreCheckpointID   primitives.ID
}

func (ExecutionMaterialization) String() string     { return "[restricted execution materialization]" }
func (e ExecutionMaterialization) GoString() string { return e.String() }

// BeginExecutionMaterialization commits the single physical Attempt and writer fence.
// Once committed, this lane never redispatches that Execution after failure.
func (s *Store) BeginExecutionMaterialization(ctx context.Context, msg *outbox.Message, i executions.QueueIntent, supported []byte, configDigest string, now time.Time) (ExecutionMaterialization, error) {
	var out ExecutionMaterialization
	tenant := msg.TenantID()
	aid, err := primitives.NewID(now)
	if err != nil {
		return out, err
	}
	sbid, err := primitives.NewID(now)
	if err != nil {
		return out, err
	}
	err = s.WithinTransaction(ctx, tenant, func(ctx context.Context, r persistence.Repositories) error {
		sess, err := r.Sessions().GetForUpdate(ctx, i.SessionID)
		if err != nil {
			return err
		}
		e, err := r.Executions().GetForUpdate(ctx, i.ExecutionID)
		if err != nil {
			return err
		}
		if e.Binding().SessionID != i.SessionID || e.Binding().SessionGeneration != i.Generation {
			return persistence.ErrConflict
		}
		if _, terminal := e.TerminalAt(); terminal {
			return markWorkDelivered(ctx, r, msg, now)
		}
		if e.State() != execution.Queued || sess.State() != session.Active || sess.ExecutionGeneration() != i.Generation {
			return persistence.ErrConflict
		}
		tx := r.(*repositories).tx
		var current bool
		err = tx.QueryRowContext(ctx, `SELECT current_execution_id=$3 FROM sessions WHERE tenant_id=$1 AND session_id=$2`, tenant, i.SessionID, i.ExecutionID).Scan(&current)
		if err != nil || !current {
			return persistence.ErrConflict
		}
		var g authority.Grant
		if e.Binding().AuthorityMode == "THINKPIXEL_AG" {
			g, err = executions.VerifyGovernedBinding(e, sess)
		} else {
			_, g, err = executions.LoadLocalBinding(ctx, r, i.ExecutionID)
			if err == nil {
				stored, loadErr := r.LocalGrants().Get(ctx, g.ID)
				if loadErr != nil || stored.State != string(authority.Active) {
					return persistence.ErrConflict
				}
			}
		}
		if err != nil || g.ID != i.GrantID || e.Binding().GrantDigest != i.GrantDigest {
			return persistence.ErrConflict
		}
		input, digest, err := r.Executions().GetInput(ctx, i.ExecutionID)
		if err != nil || digest != i.InputDigest || sandbox.Digest([]byte(input)) != digest {
			return persistence.ErrConflict
		}
		if !g.ExpiresAt.After(now) {
			return failQueuedExecution(ctx, r, msg, e, sess, g, now)
		}
		scope := sandbox.Scope{TenantID: tenant, SessionID: i.SessionID, ExecutionID: i.ExecutionID, AttemptID: aid, SandboxID: sbid, Generation: i.Generation, AttemptOrdinal: 1}
		var a workspace.Attachment
		var proofRaw, requestRaw []byte
		var workspaceGenerationID primitives.ID
		var attachment, workspaceState string
		err = tx.QueryRowContext(ctx, `SELECT w.workspace_id,w.current_generation,w.current_workspace_generation_id,COALESCE(w.current_attachment_id::text,''),w.state,w.provider_kind,w.mount_path,w.storage_profile,w.config_digest,
			w.capacity_bytes,w.access_mode,o.workspace_reference,o.state_reference,o.empty_proof,o.request
			FROM workspaces w JOIN workspace_storage_operations o USING (tenant_id,workspace_id)
			WHERE w.tenant_id=$1 AND w.session_id=$2 AND w.source_type IN ('empty','artifact') FOR UPDATE OF w`, tenant, i.SessionID).
			Scan(&a.Scope.WorkspaceID, &a.Scope.WorkspaceGeneration, &workspaceGenerationID, &attachment, &workspaceState, &a.ProviderKind, &a.MountPath, &a.StorageProfileReference, &a.ConfigurationDigest,
				&a.CapacityBytes, &a.AccessMode, &a.WorkspaceVolumeReference, &a.StateVolumeReference, &proofRaw, &requestRaw)
		var proof workspace.EmptyProof
		var request workspace.CreateRequest
		if err != nil || json.Unmarshal(proofRaw, &proof) != nil || json.Unmarshal(requestRaw, &request) != nil ||
			a.ConfigurationDigest != configDigest || proof.WorkspaceReference != a.WorkspaceVolumeReference || proof.StateReference != a.StateVolumeReference ||
			request.TenantID != tenant || request.SessionID != i.SessionID || request.WorkspaceID != a.Scope.WorkspaceID ||
			request.Operation.Digest != workspace.CreateDigest(request) || request.StateCapacityBytes <= 0 ||
			a.CapacityBytes != g.Profile.Storage.WorkspaceBytes || a.StorageProfileReference != g.Profile.Implementation.StorageProfileRef || a.AccessMode != g.Profile.Storage.AccessMode {
			return workspace.ErrIntegrity
		}
		a.StateCapacityBytes = request.StateCapacityBytes
		var checkpointID primitives.ID
		switch {
		case i.Generation == 1:
			if attachment != "" || workspaceState != "READY" || a.Scope.WorkspaceGeneration != 0 {
				return workspace.ErrConflict
			}
		case i.Generation >= 2:
			if resumed, observation, e := loadContinuation(ctx, tx, tenant, i.SessionID); e == nil &&
				workspaceState == "ATTACHED" && attachment == string(resumed.AttachmentID) &&
				resumed.WorkspaceID == a.Scope.WorkspaceID && resumed.WorkspaceGenerationID == workspaceGenerationID &&
				int64(a.Scope.WorkspaceGeneration) == resumed.WorkspaceGeneration && resumed.ExecutionGeneration+1 == int64(i.Generation) {
				parts := strings.Split(observation.AttachmentReference, "/")
				prior := strings.Split(observation.SandboxReference, "/")
				name := "resume-" + string(resumed.SandboxID)
				if len(parts) != 4 || len(prior) != 3 || parts[0] != prior[0] || prior[1] != name ||
					parts[1] == "" || parts[2] == "" || parts[3] != attachment {
					return workspace.ErrIntegrity
				}
				a.WorkspaceVolumeReference = parts[0] + "/" + name + "-workspace/" + parts[1]
				a.StateVolumeReference = parts[0] + "/" + name + "-state/" + parts[2]
				checkpointID = resumed.Request.CheckpointID
			} else {
				var head sql.NullString
				if qErr := tx.QueryRowContext(ctx, `SELECT current_checkpoint_id::text FROM sessions WHERE tenant_id=$1 AND session_id=$2`, tenant, i.SessionID).Scan(&head); qErr != nil {
					return workspace.ErrConflict
				}
				if head.Valid && head.String != "" {
					checkpointID = primitives.ID(head.String)
				}
			}
		default:
			return workspace.ErrUnsupported
		}
		a.Scope.TenantID, a.Scope.SessionID, a.Scope.ExecutionID = tenant, i.SessionID, i.ExecutionID
		a.Scope.AttemptID, a.Scope.SandboxID = aid, sbid
		a.Scope.ExecutionGeneration, a.Scope.AttemptOrdinal = i.Generation, 1
		a.Reference, a.State = string(sbid), "ATTACHED"

		if err = e.Transition(execution.Materializing, e.StateVersion(), nil, now); err != nil {
			return err
		}
		if err = r.Executions().Update(ctx, e, e.StateVersion()-1); err != nil {
			return err
		}
		physical, err := attempt.New(tenant, aid, attempt.Binding{ExecutionID: i.ExecutionID, ExecutionGeneration: i.Generation, Number: 1}, now)
		if err != nil {
			return err
		}
		if err = r.Attempts().Add(ctx, physical); err != nil {
			return err
		}
		if err = advanceAttempt(ctx, r, physical, attempt.Acquiring, nil, now); err != nil {
			return err
		}
		profile, err := canonical.Transform(g.Runtime.RuntimeProfileSnapshot)
		if err != nil || sandbox.Digest(profile) != g.ProfileDigest {
			return workspace.ErrIntegrity
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO runtime_profile_resolution_snapshots(
			tenant_id,execution_id,schema_version,profile_name,canonical_resolution,resolution_digest,implementation_reference,
			implementation_version,implementation_digest,canonical_supported_versions,supported_versions_digest,decision_reason)
			VALUES($1,$2,1,$3,$4,$5,$6,'1',$7,$8,$9,'RUNTIME_ADMITTED')`,
			tenant, i.ExecutionID, g.Profile.Name, profile, g.ProfileDigest, g.Profile.Implementation.ProviderProfileRef,
			g.ImplementationDigest, supported, sandbox.Digest(supported)); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE workspaces SET state='ATTACHED',current_attachment_id=$3,state_version=state_version+1,updated_at=$4
			WHERE tenant_id=$1 AND workspace_id=$2`, tenant, a.Scope.WorkspaceID, sbid, now); err != nil {
			return err
		}
		out = ExecutionMaterialization{g, scope, input, i.GrantDigest, a, request.ArtifactDigest, request.ArtifactFile, workspaceGenerationID, checkpointID}
		return markWorkDelivered(ctx, r, msg, now)
	})
	return out, err
}

// CheckContinuation is called during local admission for a second turn.
// The signed resume was already committed by SES-006 and the separate probe
// was confirmed removed. Its grant-free receipt authorizes no model traffic.
func CheckContinuation(ctx context.Context, r persistence.Repositories, req authority.Request) error {
	if req.Generation >= 1 {
		return nil
	}
	return authority.ErrDenied
}

func loadContinuation(ctx context.Context, tx *sql.Tx, tenant, sid primitives.ID) (sessions.ResumeIntent, sessions.ResumeObservation, error) {
	var i sessions.ResumeIntent
	var o sessions.ResumeObservation
	var intent, observation []byte
	var digest string
	err := tx.QueryRowContext(ctx, `SELECT r.intent,r.intent_digest,r.observation FROM session_resume_operations r
		JOIN sessions s USING(tenant_id,session_id)
		JOIN workspaces w USING(tenant_id,session_id)
		WHERE r.tenant_id=$1 AND r.session_id=$2 AND r.state IN ('READY','IDLE') AND r.compute_retired_at IS NOT NULL
		AND s.current_checkpoint_id=r.checkpoint_id AND w.current_attachment_id=r.attachment_id
		AND w.state='ATTACHED'`, tenant, sid).Scan(&intent, &digest, &observation)
	if err != nil || json.Unmarshal(intent, &i) != nil || json.Unmarshal(observation, &o) != nil ||
		i.Digest() != digest || i.Request.Caller.TenantID != tenant || i.Request.SessionID != sid || o.Validate() != nil {
		return i, o, persistence.ErrConflict
	}
	return i, o, nil
}

func markWorkDelivered(ctx context.Context, r persistence.Repositories, msg *outbox.Message, now time.Time) error {
	owner, fence := msg.OwnerID(), msg.ClaimFence()
	if err := msg.MarkDelivered(owner, fence, now); err != nil {
		return err
	}
	return r.Outbox().Update(ctx, msg, fence)
}

func advanceAttempt(ctx context.Context, r persistence.Repositories, a *attempt.Attempt, next attempt.State, result *attempt.TerminalResult, now time.Time) error {
	version := a.StateVersion()
	if err := a.Transition(next, version, result, now); err != nil {
		return err
	}
	return r.Attempts().Update(ctx, a, version)
}

func failQueuedExecution(ctx context.Context, r persistence.Repositories, msg *outbox.Message, e *execution.Execution, s *session.Session, g authority.Grant, now time.Time) error {
	payload := []byte(`{"reason_code":"LOCAL_GRANT_EXPIRED_BEFORE_START"}`)
	if g.External != nil {
		payload = []byte(`{"reason_code":"GOVERNED_RUN_EXPIRED_BEFORE_START"}`)
	}
	result := &execution.TerminalResult{Reference: "/v1/executions/" + string(e.ID()), Digest: sandbox.Digest(payload)}
	if err := e.Transition(execution.Failed, e.StateVersion(), result, now); err != nil {
		return err
	}
	if err := r.Executions().Update(ctx, e, e.StateVersion()-1); err != nil {
		return err
	}
	if g.External == nil {
		if err := r.LocalGrants().Transition(ctx, g.ID, 0, string(authority.Expired), now); err != nil {
			return err
		}
	}
	if err := finishSession(ctx, r, s, e.ID(), session.Idle, now); err != nil {
		return err
	}
	if err := appendRuntimeEvent(ctx, r, g.TenantID, s.ID(), e.ID(), "", e.StateVersion(), "execution.failed", runtimeevent.SourceAgentRuntime, runtimeevent.Internal, payload, now); err != nil {
		return err
	}
	return markWorkDelivered(ctx, r, msg, now)
}

func finishSession(ctx context.Context, r persistence.Repositories, s *session.Session, eid primitives.ID, next session.State, now time.Time) error {
	version := s.StateVersion()
	if err := s.Transition(next, version, now); err != nil {
		return err
	}
	res, err := r.(*repositories).tx.ExecContext(ctx, `UPDATE sessions SET state=$4,state_version=$5,current_execution_id=NULL,
		recovery_state=$6,updated_at=$7 WHERE tenant_id=$1 AND session_id=$2 AND state_version=$3 AND current_execution_id=$8`,
		s.TenantID(), s.ID(), version, s.State(), s.StateVersion(), nullString(string(s.RecoveryState())), now, eid)
	if err = affected("finish runtime Session", res, err); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"state": s.State(), "execution_generation": s.ExecutionGeneration()})
	return appendRuntimeEvent(ctx, r, s.TenantID(), s.ID(), "", "", s.StateVersion(), "session.state_changed", runtimeevent.SourceAgentRuntime, runtimeevent.Internal, payload, now)
}

// RecordTurnEvent reevaluates the authoritative fence under the event
// transaction. Frames reached it only after authenticated transport validation.
func (s *Store) RecordTurnEvent(ctx context.Context, scope sandbox.Scope, kind runtimeevent.Type, payload []byte, now time.Time) error {
	return s.WithinTransaction(ctx, scope.TenantID, func(ctx context.Context, r persistence.Repositories) error {
		tx := r.(*repositories).tx
		b, _, err := readSandboxBinding(ctx, tx, scope.TenantID, scope.SandboxID, false)
		if err != nil || b.Request.Scope != scope {
			return persistence.ErrConflict
		}
		current, err := lockSandboxFence(ctx, tx, b.Request)
		if err != nil || !current {
			return persistence.ErrConflict
		}
		e, err := r.Executions().Get(ctx, scope.ExecutionID)
		if err != nil {
			return err
		}
		classification, source := runtimeevent.Confidential, runtimeevent.SourceHarnessAdapter
		switch kind {
		case "execution.started":
			classification, source = runtimeevent.Internal, runtimeevent.SourceAgentRuntime
			a, er := r.Attempts().Get(ctx, scope.AttemptID)
			if er != nil {
				return er
			}
			if er = advanceAttempt(ctx, r, a, attempt.Starting, nil, now); er != nil {
				return er
			}
			if er = advanceAttempt(ctx, r, a, attempt.Running, nil, now); er != nil {
				return er
			}
			if er = e.Transition(execution.Running, e.StateVersion(), nil, now); er != nil {
				return er
			}
			if er = r.Executions().Update(ctx, e, e.StateVersion()-1); er != nil {
				return er
			}
		case "assistant.message.delta", "assistant.message.completed":
			if e.State() != execution.Running {
				return persistence.ErrConflict
			}
		default:
			return persistence.ErrConflict
		}
		return appendRuntimeEvent(ctx, r, scope.TenantID, scope.SessionID, scope.ExecutionID, scope.AttemptID, e.StateVersion(), kind, source, classification, payload, now)
	})
}

type ExecutionMeasurements struct {
	Usage                 *json.RawMessage                     `json:"usage,omitempty"`
	ModelCostNanoUSD      *uint64                              `json:"model_cost_nano_usd,omitempty"`
	ModelFallback         *runtimeevent.ModelFallbackReceipt   `json:"model_fallback,omitempty"`
	ToolDiagnostics       *runtimeevent.ToolDiagnosticsReceipt `json:"tool_diagnostics,omitempty"`
	ToolCalls             *uint64                              `json:"tool_calls,omitempty"`
	WorkspaceDigest       string                               `json:"final_workspace_artifact_digest,omitempty"`
	WorkspaceFile         string                               `json:"final_workspace_artifact_file,omitempty"`
	ReplayRecordingDigest string                               `json:"replay_recording_digest,omitempty"`
}

// FinishExecutionMaterialization commits a terminal result and cleanup intent. On an
// unresolved stop, retain the writer reservation and fence the Session.
func (s *Store) FinishExecutionMaterialization(ctx context.Context, w ExecutionMaterialization, success, stopped, keepForSuspend bool, reason string, measurements ExecutionMeasurements, now time.Time) error {
	b := w.Scope
	return s.WithinTransaction(ctx, b.TenantID, func(ctx context.Context, r persistence.Repositories) error {
		sess, err := r.Sessions().GetForUpdate(ctx, b.SessionID)
		if err != nil {
			return err
		}
		e, err := r.Executions().GetForUpdate(ctx, b.ExecutionID)
		if err != nil {
			return err
		}
		a, err := r.Attempts().Get(ctx, b.AttemptID)
		if err != nil || !a.IsCurrent() || a.Binding().ExecutionID != b.ExecutionID ||
			sess.State() != session.Active || sess.ExecutionGeneration() != b.Generation {
			return persistence.ErrConflict
		}
		tx := r.(*repositories).tx
		binding, _, err := readSandboxBinding(ctx, tx, b.TenantID, b.SandboxID, true)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if binding.ProviderReference != "" && !keepForSuspend {
			if er := scheduleComputeRelease(ctx, r, binding, now); er != nil {
				return er
			}
		}
		next, attemptNext, event := execution.Failed, attempt.Failed, runtimeevent.Type("execution.failed")
		if success && stopped {
			next, attemptNext, event = execution.Succeeded, attempt.Succeeded, "execution.completed"
		}
		payload, _ := json.Marshal(struct {
			State  execution.State `json:"state"`
			Reason string          `json:"reason_code"`
			ExecutionMeasurements
		}{next, reason, measurements})
		reference, digest := "/v1/executions/"+string(b.ExecutionID), sandbox.Digest(payload)
		if err = advanceAttempt(ctx, r, a, attemptNext, &attempt.TerminalResult{Reference: reference, Digest: digest}, now); err != nil {
			return err
		}
		if err = e.Transition(next, e.StateVersion(), &execution.TerminalResult{Reference: reference, Digest: digest}, now); err != nil {
			return err
		}
		if err = r.Executions().Update(ctx, e, e.StateVersion()-1); err != nil {
			return err
		}
		nextSession := session.Degraded
		if stopped {
			nextSession = session.Idle
			update, er := tx.ExecContext(ctx, `UPDATE workspaces SET state='READY',current_attachment_id=NULL,state_version=state_version+1,updated_at=$4
				WHERE tenant_id=$1 AND workspace_id=$2 AND current_attachment_id=$3 AND state='ATTACHED'`, b.TenantID, w.Attachment.Scope.WorkspaceID, b.SandboxID, now)
			if er = affected("detach runtime Workspace", update, er); er != nil {
				return er
			}
		}
		if err = finishSession(ctx, r, sess, e.ID(), nextSession, now); err != nil {
			return err
		}
		return appendRuntimeEvent(ctx, r, b.TenantID, b.SessionID, e.ID(), a.ID(), e.StateVersion(), event, runtimeevent.SourceAgentRuntime, runtimeevent.Internal, payload, now)
	})
}

func scheduleComputeRelease(ctx context.Context, r persistence.Repositories, binding sandbox.Binding, now time.Time) error {
	b := binding.Request.Scope
	op, err := primitives.NewID(now)
	if err != nil {
		return err
	}
	target := cleanup.Target{OwnerType: "sandbox-binding", TargetType: "sandbox", ProviderKind: binding.Request.Profile.Implementation.ProviderKind,
		ExternalReference: binding.ProviderReference, OwnerID: b.SandboxID, OperationID: op,
		RequestDigest: sandbox.LifecycleDigest(b.TenantID, b.SandboxID, "release", string(op)), OwnershipProofDigest: binding.Request.Operation.Digest}
	intent, err := cleanup.New(b.TenantID, op, target, now, now)
	if err != nil {
		return err
	}
	if err = r.Cleanup().Add(ctx, intent); err != nil {
		return err
	}
	return queueCompute(ctx, r.(*repositories).tx, b.TenantID, b.SandboxID)
}

func (s *Store) ScheduleComputeRelease(ctx context.Context, scope sandbox.Scope, now time.Time) error {
	return s.WithinTransaction(ctx, scope.TenantID, func(ctx context.Context, r persistence.Repositories) error {
		intent, err := loadCompute(ctx, r.(*repositories).tx, scope.TenantID, scope.SandboxID)
		if err != nil || intent.Current || intent.Binding.Request.Scope != scope || intent.Binding.ProviderReference == "" {
			return persistence.ErrConflict
		}
		if intent.Desired == sandbox.ComputeReleased {
			return nil
		}
		return scheduleComputeRelease(ctx, r, intent.Binding, now)
	})
}

func (s *Store) ComputeReleaseTargets(ctx context.Context, tenant primitives.ID, now time.Time) ([]primitives.ID, error) {
	var ids []primitives.ID
	err := s.WithinTransaction(ctx, tenant, func(ctx context.Context, r persistence.Repositories) error {
		items, err := r.Cleanup().ListDue(ctx, now, 16)
		if err != nil {
			return err
		}
		for _, item := range items {
			t := item.Target()
			if t.OwnerType == "sandbox-binding" && t.TargetType == "sandbox" && t.ProviderKind == "kubernetes-agent-sandbox" {
				ids = append(ids, t.OwnerID)
			}
		}
		return nil
	})
	return ids, err
}
