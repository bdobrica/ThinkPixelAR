package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	agentdhost "github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/host"
	"github.com/bdobrica/ThinkPixelAR/internal/app/agentd"
	executions "github.com/bdobrica/ThinkPixelAR/internal/app/execution"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
)

func (w *demoWorker) runExecutions(ctx context.Context, h *agentdhost.Host) error {
	tick := time.NewTicker(time.Second)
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

func (w *demoWorker) runExecution(ctx context.Context, h *agentdhost.Host) {
	now := time.Now().UTC()
	claim, cancel := context.WithTimeout(ctx, 10*time.Second)
	msg, err := w.store.ClaimDemoWork(claim, w.tenant, w.owner, "execution.materialize.v1", now, now.Add(time.Minute))
	if err != nil {
		cancel()
		if ctx.Err() == nil {
			w.logger.Warn("local demo could not claim Execution work")
		}
		return
	}
	if msg == nil {
		cancel()
		w.releaseDemoCompute(ctx, h)
		return
	}
	envelope := msg.Envelope()
	var i executions.QueueIntent
	if envelope.SchemaVersion != "1" || json.Unmarshal(envelope.Payload, &i) != nil {
		_ = w.store.RetryDemoWork(claim, msg, time.Now().UTC())
		cancel()
		return
	}
	supported, _ := json.Marshal(map[string]string{"agentd": "v1", "codex": codex.Version, "sandbox": "agents.x-k8s.io/v1beta1"})
	turn, err := w.store.BeginDemoExecution(claim, msg, i, supported, w.storage.ConfigurationDigest, time.Now().UTC())
	if err != nil {
		w.logger.Warn("local demo Execution materialization not committed", "execution_id", i.ExecutionID)
		_ = w.store.RetryDemoWork(claim, msg, time.Now().UTC())
	}
	cancel()
	if err != nil || turn.Scope.ExecutionID == "" {
		return
	}

	checkpoint := w.checkpoints != nil && turn.ArtifactDigest != "" && turn.Scope.Generation == 1
	var restore *agentd.RestorePin
	var turnErr error
	var governed *governedDemoRun
	var mcpToken []byte
	var beforeStart func(context.Context) error
	turnCtx, cancelTurn := context.WithCancelCause(ctx)
	defer cancelTurn(nil)
	result := agentdhost.TurnResult{Reason: "DEMO_RESTORE_REJECTED", Stopped: true}
	if turn.Scope.Generation == 2 {
		restore, turnErr = w.checkpoints.restorePin(ctx, turn)
	}
	if turnErr == nil && w.governed != nil {
		governed, turnErr = w.governed.bind(turn)
		if governed != nil {
			go governed.maintain(turnCtx, cancelTurn)
			beforeStart = governed.start
			setup, stop := context.WithTimeout(turnCtx, 75*time.Second)
			mcpToken, turnErr = governed.mcp(setup, false)
			stop()
			defer clear(mcpToken)
		}
		if turnErr != nil {
			result.Reason = "GOVERNED_RUN_PREPARATION_FAILED"
		}
	}
	if turnErr == nil {
		result, turnErr = h.RunDemoTurn(turnCtx, turn, w.storage.ConfigurationDigest, checkpoint, restore, mcpToken, beforeStart,
			func(ctx context.Context, kind runtimeevent.Type, payload []byte) error {
				return w.store.RecordDemoTurnEvent(ctx, turn.Scope, kind, payload, time.Now().UTC())
			})
	}
	final, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer stop()
	grant := turn.Grant
	if governed != nil {
		authorityErr := context.Cause(turnCtx)
		cancelTurn(nil)
		if err = governed.finish(final, result.Completed && result.Stopped && turnErr == nil); err != nil {
			w.logger.Warn("governed demo terminal report pending", "execution_id", turn.Scope.ExecutionID, "turn_reason", result.Reason, "authority_error", authorityErr, "report_error", err)
			result.Completed = false
			result.Reason = "GOVERNED_RUN_TERMINAL_UNCONFIRMED"
		}
		defer func() {
			cleanup, stop := context.WithTimeout(context.Background(), 55*time.Second)
			defer stop()
			if _, err := governed.mcp(cleanup, true); err != nil {
				w.logger.Warn("governed demo MCP cleanup pending", "execution_id", turn.Scope.ExecutionID)
			}
		}()
	} else if w.authority != nil && w.authority.Cancel(final, authority.Caller{TenantID: grant.TenantID, PrincipalDigest: grant.PrincipalDigest}, grant) != nil {
		result.Completed = false
		result.Reason = "LOCAL_GRANT_RETIREMENT_UNCONFIRMED"
	}
	keepForSuspend := checkpoint && result.Export != nil && result.Completed && turnErr == nil
	if err = w.store.FinishDemoExecution(final, turn, result.Completed && turnErr == nil, result.Stopped, keepForSuspend, result.Reason, result.Usage, time.Now().UTC()); err != nil {
		w.logger.Warn("local demo Execution result commit pending", "execution_id", i.ExecutionID)
	} else if keepForSuspend {
		archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		err = w.checkpoints.publishAndSuspend(archiveCtx, turn, *result.Export)
		cancel()
		if err != nil {
			w.logger.Warn("local demo checkpoint or suspend pending", "session_id", i.SessionID)
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			_ = w.store.ScheduleDemoRelease(cleanup, turn.Scope, time.Now().UTC())
			stop()
		}
	}
	w.releaseDemoCompute(ctx, h)
}

func (w *demoWorker) releaseDemoCompute(ctx context.Context, h *agentdhost.Host) {
	work, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	targets, err := w.store.DemoReleaseTargets(work, w.tenant, time.Now().UTC())
	if err != nil {
		return
	}
	for _, id := range targets {
		_ = h.ReconcileDemoRelease(work, w.tenant, id)
	}
}
