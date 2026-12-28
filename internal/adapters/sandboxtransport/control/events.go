package control

import (
	"bytes"
	"encoding/json"
	"unicode"
	"unicode/utf8"

	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/harness"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

const TurnEventSchema = "execution-turn.v1/event"
const MaxTurnEventBytes = 32 << 10

// TurnEvent is a bounded candidate, correlated by the authenticated Envelope
// to the same admitted EXECUTE. Its sequence belongs to this turn, not SSE.
type TurnEvent struct {
	Sequence uint64          `json:"sequence"`
	Type     string          `json:"type"`
	Payload  json.RawMessage `json:"payload"`
}

func (TurnEvent) String() string     { return "[restricted turn event]" }
func (e TurnEvent) GoString() string { return e.String() }

func (e TurnEvent) Terminal() bool {
	return e.Type == harness.ExecutionCompletionObserved || e.Type == harness.ExecutionFailureObserved
}

func DecodeTurnEvent(f *agentdv1.Envelope) (TurnEvent, error) {
	var e TurnEvent
	o := f.GetObservation()
	if o == nil || o.Kind != agentdv1.Observation_CANDIDATE_EVENT || o.PayloadSchema != TurnEventSchema ||
		o.ArtifactReference != "" || !utf8.Valid(o.Payload) || len(o.Payload) > MaxTurnEventBytes ||
		!exactJSON(o.Payload, &e) || e.Sequence == 0 || e.Sequence > 8192 {
		return TurnEvent{}, ErrControl
	}
	switch e.Type {
	case harness.ExecutionStarted:
		if !bytes.Equal(e.Payload, []byte("{}")) {
			return TurnEvent{}, ErrControl
		}
	case harness.MessageDelta:
		var delta harness.MessageDeltaPayload
		if !exactJSON(e.Payload, &delta) || len(delta.Text) == 0 || len(delta.Text) > 8192 {
			return TurnEvent{}, ErrControl
		}
		if _, err := primitives.ParseID(string(delta.MessageID)); err != nil {
			return TurnEvent{}, ErrControl
		}
		for _, r := range delta.Text {
			if (unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r') || unicode.In(r, unicode.Cf) {
				return TurnEvent{}, ErrControl
			}
		}
	case harness.MessageCompleted:
		var complete harness.MessageCompletedPayload
		if !exactJSON(e.Payload, &complete) || complete.ContentReference != "" || complete.FirstSequence == 0 || complete.LastSequence < complete.FirstSequence {
			return TurnEvent{}, ErrControl
		}
		if _, err := primitives.ParseID(string(complete.MessageID)); err != nil {
			return TurnEvent{}, ErrControl
		}
	case harness.UsageObserved:
		var usage harness.UsagePayload
		if !exactJSON(e.Payload, &usage) || usage.InputTokens > 1<<30 || usage.OutputTokens > 1<<30 {
			return TurnEvent{}, ErrControl
		}
	case harness.ExecutionCompletionObserved, harness.ExecutionFailureObserved:
		var result harness.ObservationPayload
		if !exactJSON(e.Payload, &result) || result.ResultReference != "" ||
			(e.Type == harness.ExecutionCompletionObserved && result.ReasonCode != "completed" && result.ReasonCode != "interrupted") ||
			(e.Type == harness.ExecutionFailureObserved && result.ReasonCode != "failed") {
			return TurnEvent{}, ErrControl
		}
	default:
		return TurnEvent{}, ErrControl
	}
	return e, nil
}

func exactJSON[T any](raw []byte, v *T) bool {
	if json.Unmarshal(raw, v) != nil {
		return false
	}
	encoded, err := json.Marshal(v)
	return err == nil && bytes.Equal(raw, encoded)
}
