package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	agentdhost "github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/host"
	"github.com/bdobrica/ThinkPixelAR/internal/app/agentd"
	executions "github.com/bdobrica/ThinkPixelAR/internal/app/execution"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
)

func (w *runtimeWorker) runExecutions(ctx context.Context, h *agentdhost.Host) error {
	tick := time.NewTicker(w.settings.WorkPollInterval.Duration())
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			w.runExecution(ctx, h)
		}
	}
}

func (w *runtimeWorker) runExecution(ctx context.Context, h *agentdhost.Host) {
	now := time.Now().UTC()
	claim, cancel := context.WithTimeout(ctx, w.settings.StorageTimeout.Duration())
	msg, err := w.store.ClaimRuntimeWork(claim, w.tenant, w.owner, "execution.materialize.v1", now, now.Add(w.settings.StorageTimeout.Duration()+time.Minute))
	if err != nil {
		cancel()
		if ctx.Err() == nil {
			w.logger.Warn("runtime could not claim Execution work")
		}
		return
	}
	if msg == nil {
		cancel()
		w.releaseCompute(ctx, h)
		return
	}
	envelope := msg.Envelope()
	var i executions.QueueIntent
	if envelope.SchemaVersion != "1" || json.Unmarshal(envelope.Payload, &i) != nil {
		_ = w.store.RetryRuntimeWork(claim, msg, time.Now().UTC())
		cancel()
		return
	}
	supported, _ := json.Marshal(map[string]string{"agentd": "v1", "codex": codex.Version, "sandbox": "agents.x-k8s.io/v1beta1"})
	turn, err := w.store.BeginExecutionMaterialization(claim, msg, i, supported, w.storage.ConfigurationDigest, time.Now().UTC())
	if err != nil {
		w.logger.Warn("runtime Execution materialization not committed", "execution_id", i.ExecutionID)
		_ = w.store.RetryRuntimeWork(claim, msg, time.Now().UTC())
	}
	cancel()
	if err != nil || turn.Scope.ExecutionID == "" {
		return
	}

	checkpoint := w.checkpoints != nil && turn.ArtifactDigest != "" && turn.RestoreCheckpointID == ""
	var restore *agentd.RestorePin
	var turnErr error
	var governed *governedAuthorityRun
	var mcpToken []byte
	var beforeStart func(context.Context) error
	var maxModelCostMicros *uint64
	bounded, cancelDeadline := context.WithDeadline(ctx, turn.Grant.ExpiresAt)
	defer cancelDeadline()
	turnCtx, cancelTurn := context.WithCancelCause(bounded)
	defer cancelTurn(nil)
	result := agentdhost.TurnResult{Reason: "RESTORE_REJECTED", Stopped: true}
	if turn.RestoreCheckpointID != "" {
		restore, turnErr = w.checkpoints.restorePin(ctx, turn)
	}
	if turnErr == nil && w.governed != nil {
		governed, turnErr = w.governed.bind(turn)
		if governed != nil {
			go governed.maintain(turnCtx, cancelTurn)
			beforeStart = governed.start
			maxModelCostMicros = governed.maxModelCostMicros
			if governed.owner.config.ToolCalls > 0 {
				setup, stop := context.WithTimeout(turnCtx, w.settings.ToolCredentialWait.Duration())
				var retire func() error
				mcpToken, retire, turnErr = governed.toolCredential(setup)
				stop()
				defer clear(mcpToken)
				if retire != nil {
					defer func() {
						if retire() != nil {
							w.logger.Warn("tool credential request cleanup pending", "execution_id", turn.Scope.ExecutionID)
						}
					}()
				}
			}
		}
		if turnErr != nil {
			result.Reason = "GOVERNED_RUN_PREPARATION_FAILED"
		}
	}
	if maxModelCostMicros != nil && governed.owner.config.ToolCalls > 0 {
		checkpoint = false
	}
	if turnErr == nil {
		result, turnErr = h.RunTurn(turnCtx, turn, w.storage.ConfigurationDigest, checkpoint, w.observeWorkspace, restore, mcpToken, maxModelCostMicros, beforeStart,
			func(ctx context.Context, kind runtimeevent.Type, payload []byte) error {
				if kind == "execution.started" && maxModelCostMicros != nil &&
					turn.Scope.Generation == 1 && turn.ArtifactDigest != "" {
					payload, _ = json.Marshal(map[string]any{
						"initial_workspace_artifact_digest": turn.ArtifactDigest,
						"tool_calls_limit":                  governed.owner.config.ToolCalls,
					})
				}
				return w.store.RecordTurnEvent(ctx, turn.Scope, kind, payload, time.Now().UTC())
			})
	}
	if governed != nil && governed.readToolDiagnostics != nil && result.ToolCalls != nil {
		receiptCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), w.settings.MCPRequestTimeout.Duration())
		receipt, err := governed.readToolDiagnostics(receiptCtx, *result.ToolCalls)
		stop()
		if err != nil {
			result.Completed = false
			if turnErr == nil {
				turnErr = err
				result.Reason = "TOOL_DIAGNOSTICS_UNCONFIRMED"
			}
		} else {
			result.ToolDiagnostics = receipt
		}
	}
	if turnErr != nil {
		w.logger.Warn("runtime Turn failed", "execution_id", turn.Scope.ExecutionID, "reason", result.Reason, "error", turnErr)
	}
	final, stop := context.WithTimeout(context.WithoutCancel(ctx), w.settings.FinalizeTimeout.Duration())
	defer stop()
	grant := turn.Grant
	if governed != nil {
		authorityErr := context.Cause(turnCtx)
		cancelTurn(nil)
		if err = governed.finish(final, result.Completed && result.Stopped && turnErr == nil); err != nil {
			w.logger.Warn("governed terminal report pending", "execution_id", turn.Scope.ExecutionID, "turn_reason", result.Reason, "authority_error", authorityErr, "report_error", err)
			if result.Completed || result.Reason == "" {
				result.Reason = "GOVERNED_RUN_TERMINAL_UNCONFIRMED"
			}
			result.Completed = false
			result.ReplayRecordingDigest = ""
		}
	} else if w.authority != nil && w.authority.Cancel(final, authority.Caller{TenantID: grant.TenantID, PrincipalDigest: grant.PrincipalDigest}, grant) != nil {
		result.Completed = false
		result.Reason = "LOCAL_GRANT_RETIREMENT_UNCONFIRMED"
	}
	var workspaceFile string
	if w.observeWorkspace {
		if result.Completed && turnErr == nil && result.WorkspaceDigest != "" {
			workspaceFile = turn.ArtifactFile
		} else {
			result.WorkspaceDigest = ""
		}
	}
	keepForSuspend := checkpoint && result.Export != nil && result.Completed && turnErr == nil
	if err = w.store.FinishExecutionMaterialization(final, turn, result.Completed && turnErr == nil, result.Stopped, keepForSuspend, result.Reason, postgres.ExecutionMeasurements{Usage: result.Usage, ModelCostNanoUSD: result.ModelCostNanoUSD,
		ModelFallback: result.ModelFallback, ToolDiagnostics: result.ToolDiagnostics, ToolCalls: result.ToolCalls, WorkspaceDigest: result.WorkspaceDigest, WorkspaceFile: workspaceFile, ReplayRecordingDigest: result.ReplayRecordingDigest}, time.Now().UTC()); err != nil {
		w.logger.Warn("runtime Execution result commit pending", "execution_id", i.ExecutionID)
	} else if keepForSuspend {
		archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.settings.CheckpointTimeout.Duration())
		err = w.checkpoints.publishCheckpoint(archiveCtx, turn, *result.Export)
		cancel()
		if err != nil {
			w.logger.Warn("runtime checkpoint publication pending", "session_id", i.SessionID, "error", err)
			cleanup, stop := context.WithTimeout(context.Background(), w.settings.StorageTimeout.Duration())
			_ = w.store.ScheduleComputeRelease(cleanup, turn.Scope, time.Now().UTC())
			stop()
		}
	}
	w.releaseCompute(ctx, h)
}

func (w *runtimeWorker) releaseCompute(ctx context.Context, h *agentdhost.Host) {
	work, stop := context.WithTimeout(ctx, w.settings.StorageTimeout.Duration())
	defer stop()
	targets, err := w.store.ComputeReleaseTargets(work, w.tenant, time.Now().UTC())
	if err != nil {
		return
	}
	for _, id := range targets {
		_ = h.ReconcileRelease(work, w.tenant, id)
	}
}
