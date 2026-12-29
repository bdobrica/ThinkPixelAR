package agentd

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimebinding"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/harness"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type modelDisclosure struct {
	key, mcp string
	tail     map[primitives.ID]string
}

func (d modelDisclosure) MessageText(_ context.Context, id primitives.ID, fragment string) (string, error) {
	joined := d.tail[id] + fragment
	if strings.Contains(joined, d.key) || d.mcp != "" && strings.Contains(joined, d.mcp) {
		return "", control.ErrControl
	}
	d.tail[id] = joined[max(0, len(joined)-max(len(d.key), len(d.mcp))+1):]
	return fragment, nil
}

func (modelDisclosure) ProcessOutput(context.Context, primitives.ID, string) (string, error) {
	return "", nil
}

type turnObservation struct {
	frame *agentdv1.Envelope
	err   error
}

func (p *Processes) turnObservations(ctx context.Context, f *agentdv1.Envelope, adapterDigest string) <-chan turnObservation {
	output := make(chan turnObservation)
	b := f.Binding
	p.gate.Lock()
	c := p.current
	p.gate.Unlock()
	go func() {
		defer close(output)
		if f.DeadlineUnixMs > 0 {
			// The received command deadline can only narrow the control lifetime.
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, time.UnixMilli(f.DeadlineUnixMs))
			defer cancel()
		}
		deliver := func(o turnObservation) bool {
			select {
			case output <- o:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if c == nil || c.codex == nil || c.modelKey == "" {
			deliver(turnObservation{err: ErrControl})
			return
		}
		handle := harness.HarnessHandle{
			ID: primitives.ID(f.HarnessHandle), ProcessInstanceID: c.id, VendorSessionReference: c.threadID,
			AdapterKind: codex.Kind, AdapterBuildDigest: adapterDigest, NegotiationDigest: f.GetCommand().ConfigurationDigest,
			Fence: harness.Fence{TenantID: primitives.ID(b.TenantId), SessionID: primitives.ID(b.SessionId),
				ExecutionID: primitives.ID(b.ExecutionId), AttemptID: primitives.ID(b.AttemptId),
				SandboxBindingID: primitives.ID(b.SandboxBindingId), Generation: b.SessionGeneration, AttemptOrdinal: 1},
		}
		operation := runtimebinding.OperationIdentity{ID: primitives.ID(f.OperationId), RequestDigest: f.RequestDigest}
		stream, err := c.codex.Events(handle, operation, harness.Capabilities{
			harness.StructuredEvents: harness.Supported, harness.Streaming: harness.Supported,
			harness.UsageObservation: harness.Supported, harness.StructuredProcessEvents: harness.Supported,
			harness.StructuredToolEvents: harness.Supported,
		}, harness.AdapterLimits{EventBytes: control.MaxTurnEventBytes, EventsPerSecond: 256, BufferedEvents: 1},
			modelDisclosure{key: c.modelKey, mcp: c.mcpToken, tail: map[primitives.ID]string{}})
		if err != nil {
			deliver(turnObservation{err: err})
			return
		}
		defer stream.Close()
		started := time.Now()
		var sequence uint64
		for {
			event, e := stream.Next(ctx)
			if e == io.EOF {
				return
			}
			if e != nil {
				if p.logger != nil {
					d := codex.DescribeEventFailure(stream)
					p.logger.Warn("Codex event stream failed", "operation_id", f.OperationId, "process_id", c.id,
						"connection_epoch", f.ConnectionEpoch, "reason", d.Reason, "frame_kind", d.FrameKind, "frame_bytes", d.FrameBytes,
						"last_adapter_sequence", d.LastSequence, "last_offered_sequence", sequence, "elapsed_ms", time.Since(started).Milliseconds())
				}
				deliver(turnObservation{err: e})
				return
			}
			switch event.Type {
			case harness.ExecutionStarted, harness.MessageDelta, harness.MessageCompleted, harness.UsageObserved,
				harness.ExecutionCompletionObserved, harness.ExecutionFailureObserved:
			default:
				continue
			}
			sequence++
			if p.logger != nil && (event.Type == harness.ExecutionCompletionObserved || event.Type == harness.ExecutionFailureObserved) {
				p.logger.Info("Codex terminal event observed", "operation_id", f.OperationId, "process_id", c.id,
					"connection_epoch", f.ConnectionEpoch, "event_type", event.Type, "turn_sequence", sequence)
			}
			raw, _ := json.Marshal(control.TurnEvent{Sequence: sequence, Type: event.Type, Payload: event.Content.Inline})
			frame := &agentdv1.Envelope{OperationId: f.OperationId, RequestDigest: f.RequestDigest,
				HarnessHandle: f.HarnessHandle, Body: &agentdv1.Envelope_Observation{Observation: &agentdv1.Observation{
					Kind: agentdv1.Observation_CANDIDATE_EVENT, PayloadSchema: control.TurnEventSchema, Payload: raw}}}
			if !deliver(turnObservation{frame: frame}) {
				return
			}
		}
	}()
	return output
}
