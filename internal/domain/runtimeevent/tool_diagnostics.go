package runtimeevent

import "github.com/bdobrica/ThinkPixelAR/internal/primitives"

// ToolDiagnosticsReceipt is TG's tool evidence for the closed slot of the
// current governed Run. An absent Tool means the slot was unused.
type ToolDiagnosticsReceipt struct {
	Version string           `json:"schema_version"`
	RunID   primitives.ID    `json:"run_id"`
	Tool    *ToolObservation `json:"tool,omitempty"`
}

type ToolObservation struct {
	ID        string                `json:"tool_id"`
	Version   string                `json:"tool_version"`
	Outcome   string                `json:"outcome"`
	Guardrail *ToolGuardrailReceipt `json:"guardrail,omitempty"`
}

type ToolGuardrailReceipt struct {
	EvaluationID string `json:"evaluation_id"`
	Policy       string `json:"policy"`
	Stage        string `json:"stage"`
	Decision     string `json:"decision"`
}
