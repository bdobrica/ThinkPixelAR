package runtimeevent

// ModelFallbackReceipt describes measured alternate dispatches from a
// retired budget key. All use the same pinned pair and pre-dispatch reason.
type ModelFallbackReceipt struct {
	SchemaVersion string `json:"schema_version"`
	FromRoute     string `json:"from_route"`
	ToRoute       string `json:"to_route"`
	Reason        string `json:"reason"`
	Count         uint64 `json:"count"`
}
