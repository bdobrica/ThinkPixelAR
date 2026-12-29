// Package agentdserver hosts trusted AR-side transport application handling.
package agentdserver

import (
	"bytes"
	"context"
	"errors"
	"time"

	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	grpctransport "github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/grpc"
	transport "github.com/bdobrica/ThinkPixelAR/internal/ports/sandboxtransport"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

var ErrSession = errors.New("agentd session stopped")

type Rotation interface {
	Rotate(context.Context, transport.Peer, primitives.ID, uint64, *agentdv1.Rotation) (*agentdv1.Rotation, error)
}

// Command is trusted control-plane intent. Supplying it never bypasses the
// Session's current-authority checks and durable claim before Send.
type Command struct {
	OperationID, ConfigurationDigest, HarnessHandle string
	Kind                                            agentdv1.Command_Kind
	Payload                                         []byte // Canonical, bounded execution input; never logged.
	ModelKey                                        []byte `json:"-"` // START only, authenticated transport; never journaled.
	MCPToken                                        []byte `json:"-"`
	WaitForTurn                                     bool   // STOP only, after the approved terminal observation.
	Deadline                                        time.Time
	mcpStart                                        []byte
}

type Handler struct {
	Rotation Rotation
	Outcomes transport.CommandOutcomes
	// Plan returns a copied, bounded operator plan for an already admitted binding.
	// It is not a grant issuer or a sandbox-supplied command queue.
	Plan func(context.Context, transport.Peer) ([]Command, error)
	// BeforeStart ties the first guest launch to current external execution authority.
	BeforeStart func(context.Context, transport.Peer) error
	// Observe consumes untrusted hints synchronously with bounded work. It must
	// never promote process reports to authoritative Attempt/Execution state.
	Observe func(context.Context, *agentdv1.Envelope) error
}

func (h Handler) Serve(ctx context.Context, s *grpctransport.Session) error {
	if h.Rotation == nil || h.Outcomes == nil || h.Plan == nil || h.Observe == nil || s == nil {
		return ErrSession
	}
	defer s.Close()
	plan, err := h.Plan(ctx, s.Peer())
	if err != nil || len(plan) > 128 {
		return ErrSession
	}
	// Take ownership of transient input bytes; an external plan mutation must
	// not change the operation after its digest/outcome is checked.
	owned := make([]Command, len(plan))
	copy(owned, plan)
	defer func() {
		for i := range owned {
			clear(owned[i].mcpStart)
		}
	}()
	for i := range owned {
		if len(owned[i].Payload) > control.MaxTurnPayloadBytes || (len(owned[i].ModelKey) != 0 && (owned[i].Kind != agentdv1.Command_START || len(owned[i].Payload) != 0 || !control.ValidModelKey(owned[i].ModelKey))) {
			return ErrSession
		}
		owned[i].Payload = bytes.Clone(owned[i].Payload)
		owned[i].ModelKey = bytes.Clone(owned[i].ModelKey)
		if len(owned[i].MCPToken) != 0 {
			if !control.ValidModelKey(owned[i].ModelKey) || !control.ValidMCPToken(owned[i].MCPToken) {
				return ErrSession
			}
			owned[i].mcpStart = append(bytes.Clone(owned[i].ModelKey), owned[i].MCPToken...)
			owned[i].MCPToken = nil
		}
	}
	plan = owned
	defer func() {
		for i := range plan {
			clear(plan[i].Payload)
			clear(plan[i].ModelKey)
		}
	}()
	w := s.Welcome()
	deadline, ok := s.Context().Deadline()
	if !ok {
		return ErrSession
	}
	var sequence uint64
	send := func(f *agentdv1.Envelope) error {
		id, err := primitives.NewID(time.Now())
		if err != nil {
			return ErrSession
		}
		sequence++
		f.Major, f.Minor = w.Major, w.Minor
		f.Binding, f.ConnectionId, f.ConnectionEpoch = w.Binding, w.ConnectionId, w.ConnectionEpoch
		f.MessageId, f.Sequence, f.SentUnixMs = string(id), sequence, time.Now().UnixMilli()
		if f.DeadlineUnixMs == 0 || f.DeadlineUnixMs > deadline.UnixMilli() {
			f.DeadlineUnixMs = deadline.UnixMilli()
		}
		return s.Send(f)
	}
	type received struct {
		frame *agentdv1.Envelope
		err   error
	}
	input := make(chan received, 1)
	go func() {
		for {
			f, e := s.Recv()
			select {
			case input <- received{f, e}:
			case <-s.Context().Done():
				return
			}
			if e != nil {
				return
			}
		}
	}()
	// Bound dispatch polling and serialize commands with incoming renewal.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	index := 0
	pending := ""
	turnFinished := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.Context().Done():
			return nil
		case <-ticker.C:
			if pending != "" || index == len(plan) {
				continue
			}
			c := plan[index]
			if c.WaitForTurn && !turnFinished {
				continue
			}
			digest := control.Digest(c.Kind, c.ConfigurationDigest, c.HarnessHandle)
			schema := control.Capability
			payload := c.Payload
			if c.Kind == agentdv1.Command_EXECUTE {
				digest = control.TurnDigest(c.ConfigurationDigest, c.HarnessHandle, c.Payload)
				schema = control.TurnCapability
			}
			if len(c.mcpStart) != 0 {
				schema, payload = control.MCPCapability, c.mcpStart
				digest = control.MCPStartDigest(c.ConfigurationDigest, c.HarnessHandle, payload)
			} else if len(c.ModelKey) != 0 {
				digest = control.ModelStartDigest(c.ConfigurationDigest, c.HarnessHandle, c.ModelKey)
				schema, payload = control.ModelCapability, c.ModelKey
			}
			outcome, readErr := h.Outcomes.CommandOutcome(ctx, s.Peer().Identity.TenantID, s.Peer().Identity.SandboxID, primitives.ID(c.OperationID), digest)
			if readErr == nil {
				if outcome != transport.DispatchAcknowledged {
					return ErrSession
				}
				index++
				continue
			}
			if !errors.Is(readErr, transport.ErrCommandNotFound) {
				return ErrSession
			}
			if c.Kind == agentdv1.Command_START && h.BeforeStart != nil && h.BeforeStart(ctx, s.Peer()) != nil {
				return ErrSession
			}
			// An absent outcome is never itself permission. Send's
			// concrete frame policy must atomically claim the new operation; any
			// existing, conflicting or ambiguous claim rejects before delivery.
			f := &agentdv1.Envelope{OperationId: c.OperationID, HarnessHandle: c.HarnessHandle, RequestDigest: digest, DeadlineUnixMs: c.Deadline.UnixMilli(), Body: &agentdv1.Envelope_Command{Command: &agentdv1.Command{Kind: c.Kind, ConfigurationDigest: c.ConfigurationDigest, PayloadSchema: schema, Payload: payload}}}
			f.SentUnixMs = time.Now().UnixMilli()
			if control.Command(f, c.ConfigurationDigest) != nil || send(f) != nil {
				return ErrSession
			}
			pending = c.OperationID
		case result := <-input:
			if result.err != nil {
				return ErrSession
			}
			f := result.frame
			if r := f.GetRotation(); r != nil {
				if pending != "" {
					return ErrSession
				}
				reply, err := h.Rotation.Rotate(ctx, s.Peer(), primitives.ID(w.ConnectionId), w.ConnectionEpoch, r)
				if err != nil {
					return ErrSession
				}
				err = send(&agentdv1.Envelope{Body: &agentdv1.Envelope_Rotation{Rotation: reply}})
				clear(reply.PrivateKeyPem)
				clear(reply.CertificatePem)
				if err != nil {
					return err
				}
				// Keep the stream alive while agentd installs the reply. Closing
				// immediately can race its credential installation with EOF.
				settle := time.NewTimer(5 * time.Second)
				defer settle.Stop()
				select {
				case <-ctx.Done():
				case <-s.Context().Done():
				case <-settle.C:
				}
				return nil
			}
			if f.OperationId != "" && f.OperationId == pending {
				if f.GetFailure() != nil {
					return ErrSession
				}
				if f.GetAcknowledgement() != nil {
					pending = ""
					index++
				}
			}
			if f.GetHeartbeat() != nil || f.GetObservation() != nil {
				if h.Observe(ctx, f) != nil {
					return ErrSession
				}
				if f.GetObservation().GetPayloadSchema() == control.TurnEventSchema {
					event, e := control.DecodeTurnEvent(f)
					if e != nil {
						return ErrSession
					}
					turnFinished = event.Terminal()
				}
				if send(&agentdv1.Envelope{Body: &agentdv1.Envelope_Acknowledgement{Acknowledgement: &agentdv1.Acknowledgement{MessageId: f.MessageId, AcceptedSequence: f.Sequence}}}) != nil {
					return ErrSession
				}
			}
		}
	}
}
