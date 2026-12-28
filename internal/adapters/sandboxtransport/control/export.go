package control

import (
	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
)

const DemoExportSchema = "codex-bounded-checkpoint.v1"
const MaxDemoRollout = 120 << 10
const MaxDemoWorkspaceFile = 64 << 10

type DemoExport struct {
	Workspace []byte             `json:"workspace"`
	Codex     codex.RestoreState `json:"codex"`
}

func (DemoExport) String() string     { return "[restricted checkpoint export]" }
func (e DemoExport) GoString() string { return e.String() }

func DecodeDemoExport(f *agentdv1.Envelope) (DemoExport, error) {
	var out DemoExport
	o := f.GetObservation()
	if o == nil || o.Kind != agentdv1.Observation_CHECKPOINT_PREPARED || o.PayloadSchema != DemoExportSchema ||
		o.ArtifactReference != "" || len(o.Payload) > 256<<10 || !exactJSON(o.Payload, &out) ||
		len(out.Workspace) == 0 || len(out.Workspace) > MaxDemoWorkspaceFile || len(out.Codex.Rollout) > MaxDemoRollout {
		return DemoExport{}, ErrControl
	}
	if _, err := out.Codex.RestorePath("/workspace"); err != nil {
		return DemoExport{}, ErrControl
	}
	return out, nil
}
