package control

import (
	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
)

const CheckpointExportSchema = "codex-bounded-checkpoint.v1"
const MaxCheckpointRollout = 120 << 10
const MaxCheckpointWorkspaceFile = 64 << 10

type CheckpointExport struct {
	Workspace []byte             `json:"workspace"`
	Codex     codex.RestoreState `json:"codex"`
}

// CheckpointRestore is the signed vendor metadata stored with a rollout.
type CheckpointRestore struct {
	codex.RestoreState
	WorkspaceFile string `json:"workspace_file,omitempty"`
}

func (CheckpointExport) String() string     { return "[restricted checkpoint export]" }
func (e CheckpointExport) GoString() string { return e.String() }

func DecodeCheckpointExport(f *agentdv1.Envelope) (CheckpointExport, error) {
	var out CheckpointExport
	o := f.GetObservation()
	if o == nil || o.Kind != agentdv1.Observation_CHECKPOINT_PREPARED || o.PayloadSchema != CheckpointExportSchema ||
		o.ArtifactReference != "" || len(o.Payload) > 256<<10 || !exactJSON(o.Payload, &out) ||
		len(out.Workspace) == 0 || len(out.Workspace) > MaxCheckpointWorkspaceFile || len(out.Codex.Rollout) > MaxCheckpointRollout {
		return CheckpointExport{}, ErrControl
	}
	if _, err := out.Codex.RestorePath("/workspace"); err != nil {
		return CheckpointExport{}, ErrControl
	}
	return out, nil
}
