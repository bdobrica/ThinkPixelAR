package agentd

import (
	"context"
	"log/slog"

	"github.com/bdobrica/ThinkPixelAR/internal/telemetry"
)

func runControlled(ctx context.Context, b *TransportBootstrap, logger *slog.Logger) error {
	c := b.Config()
	p, err := NewProcessControl(c)
	if err != nil {
		return err
	}
	logger = telemetry.WithCorrelation(logger, telemetry.Correlation{
		SessionID: c.Binding.SessionId, ExecutionID: c.Binding.ExecutionId, AttemptID: c.Binding.AttemptId,
	}).With("component", "thinkpixel-agentd", "sandbox_id", c.Binding.SandboxBindingId, "generation", c.Binding.SessionGeneration)
	p.processes.logger = logger
	logger.Info("agent supervisor connecting")
	p.supervisor = ctx
	err = RunConnections(ctx, b, ConnectionHooks{Check: p.CheckClient, Serve: p.Serve, Disconnected: func(cleanup context.Context) error {
		// Local cancellation uses the one permanent shutdown below (or already
		// started by Serve for reporting), not a second independent stop budget.
		if ctx.Err() != nil {
			return nil
		}
		return p.Disconnected(cleanup)
	}})
	// The immutable projection cannot supply replacement credentials. On failure
	// exit after bounded shutdown; AR must fence and replace this sandbox.
	if stopErr := p.processes.Shutdown(context.Background(), nil); stopErr != nil {
		logger.Error("agent supervisor cleanup failed", "process_state", p.processes.Status().State.String())
		return stopErr
	}
	logger.Info("agent supervisor stopped", "process_state", p.processes.Status().State.String())
	return err
}
