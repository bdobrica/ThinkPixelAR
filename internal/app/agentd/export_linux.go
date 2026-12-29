package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	"golang.org/x/sys/unix"
)

func (p *Processes) stopWithCheckpointExport(ctx context.Context, id primitives.ID) ([]byte, error) {
	var child *child
	_, err := p.operation(ctx, p.stopBudget(), func(ctx context.Context) (primitives.ID, error) {
		child = p.current
		if child == nil || child.id != id || !p.checkpointExport {
			return "", ErrCheckpoint
		}
		child.exportRequested.Store(true)
		return "", p.stop(ctx, id, false)
	})
	if err != nil {
		return nil, err
	}
	if len(child.export) == 0 {
		return nil, ErrCheckpoint
	}
	raw := child.export
	child.export = nil
	return raw, nil
}

// exportCheckpoint runs after the supervised process group is reaped and before
// its disposable home is removed. Only the approved Workspace file and one pinned
// Codex rollout are eligible. No archive, credential, config or home is copied.
func (c *child) exportCheckpoint() ([]byte, error) {
	if !codex.ValidThreadID(c.threadID) || c.codexHome == "" || c.modelKey == "" {
		return nil, ErrCheckpoint
	}
	work, err := os.OpenRoot(c.owner.config.WorkingDirectory)
	if err != nil {
		return nil, ErrCheckpoint
	}
	defer work.Close()
	name, _ := workspace.ArtifactFilename(c.owner.workspaceFile)
	entries, err := fs.ReadDir(work.FS(), ".")
	if err != nil || len(entries) != 1 || entries[0].Name() != name || !entries[0].Type().IsRegular() {
		return nil, fmt.Errorf("%w: unexpected workspace contents", ErrCheckpoint)
	}
	content, err := readCheckpointFile(work, name, control.MaxCheckpointWorkspaceFile)
	if err != nil {
		return nil, err
	}
	defer clear(content)
	home, err := os.OpenRoot(filepath.Join(c.codexHome, "codex"))
	if err != nil {
		return nil, ErrCheckpoint
	}
	defer home.Close()
	files, err := fs.Glob(home.FS(), "sessions/*/*/*/rollout-*-"+c.threadID+".jsonl")
	if err != nil || len(files) != 1 {
		return nil, fmt.Errorf("%w: expected one rollout", ErrCheckpoint)
	}
	raw, err := readCheckpointFile(home, files[0], control.MaxCheckpointRollout)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	if bytes.Contains(content, []byte(c.modelKey)) || bytes.Contains(raw, []byte(c.modelKey)) {
		return nil, ErrCheckpoint
	}
	if c.mcpToken != "" && (bytes.Contains(content, []byte(c.mcpToken)) || bytes.Contains(raw, []byte(c.mcpToken))) {
		return nil, ErrCheckpoint
	}
	state := codex.RestoreState{ThreadID: c.threadID, Protocol: codex.Version, SHA256: strings.TrimPrefix(workspace.EvidenceDigest(raw), "sha256:"), Rollout: raw}
	if _, err := state.RestorePath(c.owner.config.WorkingDirectory); err != nil {
		return nil, fmt.Errorf("%w: rollout identity rejected", ErrCheckpoint)
	}
	return json.Marshal(control.CheckpointExport{Workspace: content, Codex: state})
}

func readCheckpointFile(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrCheckpoint
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 1 || stat.Size() > limit {
		return nil, ErrCheckpoint
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) != stat.Size() {
		clear(b)
		return nil, ErrCheckpoint
	}
	return b, nil
}

func newProcessesWithRestore(c Config) (*Processes, error) {
	if c.Validate() != nil || c.Restore == nil {
		return nil, ErrConfig
	}
	state, err := os.OpenRoot("/state")
	if err != nil {
		return nil, ErrCheckpoint
	}
	defer state.Close()
	work, err := os.OpenRoot("/workspace")
	if err != nil {
		return nil, ErrCheckpoint
	}
	defer work.Close()
	name, _ := workspace.ArtifactFilename(c.WorkspaceFile)
	buffer, err := readCheckpointFile(work, name, control.MaxCheckpointWorkspaceFile)
	if err != nil || workspace.EvidenceDigest(buffer) != c.Restore.WorkspaceDigest {
		clear(buffer)
		return nil, ErrCheckpoint
	}
	clear(buffer)
	raw, err := readCheckpointFile(state, "rollout.jsonl", control.MaxCheckpointRollout)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return NewProcessesWithCodexRestore(c, codex.RestoreState{ThreadID: c.Restore.ThreadID, Protocol: codex.Version,
		SHA256: c.Restore.RolloutSHA256, Rollout: raw})
}
