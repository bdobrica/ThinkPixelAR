package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type SessionSummary struct {
	SessionID          string    `json:"session_id"`
	State              string    `json:"state"`
	StateVersion       int64     `json:"state_version"`
	Generation         uint64    `json:"execution_generation"`
	AgentID            string    `json:"agent_id"`
	AgentVersionID     string    `json:"agent_version_id"`
	WorkspaceID        string    `json:"workspace_id,omitempty"`
	CurrentExecutionID string    `json:"current_execution_id,omitempty"`
	HeadCheckpointID   string    `json:"head_checkpoint_id,omitempty"`
	ActiveSandboxID    string    `json:"active_sandbox_id,omitempty"`
	ActiveSandboxRef   string    `json:"active_sandbox_ref,omitempty"`
	ActiveSandboxState string    `json:"active_sandbox_state,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type ExecutionSummary struct {
	ExecutionID     string     `json:"execution_id"`
	SessionID       string     `json:"session_id"`
	Generation      uint64     `json:"generation"`
	State           string     `json:"state"`
	RunReference    string     `json:"run_reference,omitempty"`
	SandboxID       string     `json:"sandbox_id,omitempty"`
	ProviderRef     string     `json:"provider_reference,omitempty"`
	SandboxState    string     `json:"sandbox_state,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	TerminalAt      *time.Time `json:"terminal_at,omitempty"`
}

func (s *Store) ListSessions(ctx context.Context, tenantID primitives.ID, limit int) ([]SessionSummary, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	items := make([]SessionSummary, 0)
	err := s.WithinTransaction(ctx, tenantID, func(ctx context.Context, r persistence.Repositories) error {
		tx := r.(*repositories).tx
		rows, err := tx.QueryContext(ctx, `
			SELECT s.session_id, s.state, s.state_version, s.execution_generation,
			       s.agent_id, s.agent_version_id,
			       COALESCE(w.workspace_id::text, ''),
			       COALESCE(s.current_execution_id::text, ''),
			       COALESCE(s.current_checkpoint_id::text, ''),
			       COALESCE(sb.sandbox_binding_id::text, ''),
			       COALESCE(sb.provider_reference, ''),
			       COALESCE(sb.state, ''),
			       s.created_at, s.updated_at
			FROM sessions s
			LEFT JOIN workspaces w ON w.tenant_id = s.tenant_id AND w.session_id = s.session_id
			LEFT JOIN LATERAL (
				SELECT sandbox_binding_id, provider_reference, state
				FROM sandbox_bindings
				WHERE tenant_id = s.tenant_id AND session_id = s.session_id
				  AND state NOT IN ('RELEASED', 'FAILED')
				ORDER BY created_at DESC LIMIT 1
			) sb ON true
			WHERE s.tenant_id = $1
			ORDER BY s.updated_at DESC, s.session_id DESC
			LIMIT $2`, tenantID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item SessionSummary
			if err := rows.Scan(
				&item.SessionID, &item.State, &item.StateVersion, &item.Generation,
				&item.AgentID, &item.AgentVersionID, &item.WorkspaceID,
				&item.CurrentExecutionID, &item.HeadCheckpointID,
				&item.ActiveSandboxID, &item.ActiveSandboxRef, &item.ActiveSandboxState,
				&item.CreatedAt, &item.UpdatedAt,
			); err != nil {
				return err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			item.UpdatedAt = item.UpdatedAt.UTC()
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

func (s *Store) GetSessionSummary(ctx context.Context, tenantID, sessionID primitives.ID) (SessionSummary, []ExecutionSummary, error) {
	var item SessionSummary
	execs := make([]ExecutionSummary, 0)
	err := s.WithinTransaction(ctx, tenantID, func(ctx context.Context, r persistence.Repositories) error {
		tx := r.(*repositories).tx
		err := tx.QueryRowContext(ctx, `
			SELECT s.session_id, s.state, s.state_version, s.execution_generation,
			       s.agent_id, s.agent_version_id,
			       COALESCE(w.workspace_id::text, ''),
			       COALESCE(s.current_execution_id::text, ''),
			       COALESCE(s.current_checkpoint_id::text, ''),
			       COALESCE(sb.sandbox_binding_id::text, ''),
			       COALESCE(sb.provider_reference, ''),
			       COALESCE(sb.state, ''),
			       s.created_at, s.updated_at
			FROM sessions s
			LEFT JOIN workspaces w ON w.tenant_id = s.tenant_id AND w.session_id = s.session_id
			LEFT JOIN LATERAL (
				SELECT sandbox_binding_id, provider_reference, state
				FROM sandbox_bindings
				WHERE tenant_id = s.tenant_id AND session_id = s.session_id
				  AND state NOT IN ('RELEASED', 'FAILED')
				ORDER BY created_at DESC LIMIT 1
			) sb ON true
			WHERE s.tenant_id = $1 AND s.session_id = $2`, tenantID, sessionID).Scan(
			&item.SessionID, &item.State, &item.StateVersion, &item.Generation,
			&item.AgentID, &item.AgentVersionID, &item.WorkspaceID,
			&item.CurrentExecutionID, &item.HeadCheckpointID,
			&item.ActiveSandboxID, &item.ActiveSandboxRef, &item.ActiveSandboxState,
			&item.CreatedAt, &item.UpdatedAt,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return persistence.ErrNotFound
		}
		if err != nil {
			return err
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()

		rows, err := tx.QueryContext(ctx, `
			SELECT e.execution_id, e.session_id, e.session_generation, e.state,
			       COALESCE(e.external_run_id, ''),
			       COALESCE(sb.sandbox_binding_id::text, ''),
			       COALESCE(sb.provider_reference, ''),
			       COALESCE(sb.state, ''),
			       e.created_at, e.terminal_at
			FROM executions e
			LEFT JOIN LATERAL (
				SELECT sandbox_binding_id, provider_reference, state
				FROM sandbox_bindings
				WHERE tenant_id = e.tenant_id AND execution_id = e.execution_id
				ORDER BY created_at DESC LIMIT 1
			) sb ON true
			WHERE e.tenant_id = $1 AND e.session_id = $2
			ORDER BY e.created_at ASC, e.execution_id ASC
			LIMIT 100`, tenantID, sessionID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var ex ExecutionSummary
			var term sql.NullTime
			if err := rows.Scan(
				&ex.ExecutionID, &ex.SessionID, &ex.Generation, &ex.State,
				&ex.RunReference, &ex.SandboxID, &ex.ProviderRef, &ex.SandboxState,
				&ex.CreatedAt, &term,
			); err != nil {
				return err
			}
			ex.CreatedAt = ex.CreatedAt.UTC()
			if term.Valid {
				t := term.Time.UTC()
				ex.TerminalAt = &t
			}
			execs = append(execs, ex)
		}
		return rows.Err()
	})
	return item, execs, err
}

// MarkSessionComputeDestroyed transitions an IDLE/READY Session to SUSPENDED,
// schedules compute release for any unreleased sandboxes of this Session, and
// returns the sandbox binding IDs to delete synchronously in Kubernetes.
func (s *Store) MarkSessionComputeDestroyed(ctx context.Context, tenantID, sessionID primitives.ID, now time.Time) ([]primitives.ID, error) {
	var releaseIDs []primitives.ID
	err := s.WithinTransaction(ctx, tenantID, func(ctx context.Context, r persistence.Repositories) error {
		sess, err := r.Sessions().GetForUpdate(ctx, sessionID)
		if err != nil {
			return err
		}
		if sess.State() == session.Active || sess.State() == session.Provisioning {
			return persistence.ErrConflict
		}
		tx := r.(*repositories).tx
		rows, err := tx.QueryContext(ctx, `
			SELECT sandbox_binding_id
			FROM sandbox_bindings
			WHERE tenant_id=$1 AND session_id=$2 AND state NOT IN ('RELEASED', 'FAILED')`,
			tenantID, sessionID)
		if err != nil {
			return err
		}
		var ids []primitives.ID
		for rows.Next() {
			var id primitives.ID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		for _, sbid := range ids {
			b, _, err := readSandboxBinding(ctx, tx, tenantID, sbid, true)
			if err == nil && b.ProviderReference != "" {
				_ = scheduleComputeRelease(ctx, r, b, now)
				releaseIDs = append(releaseIDs, sbid)
			}
		}
		if sess.State() != session.Suspended {
			nextVersion := sess.StateVersion() + 1
			if _, err := tx.ExecContext(ctx, `
				UPDATE sessions SET state='SUSPENDED', state_version=$3, updated_at=$4
				WHERE tenant_id=$1 AND session_id=$2`,
				tenantID, sessionID, nextVersion, now); err != nil {
				return err
			}
			payload, _ := json.Marshal(map[string]any{
				"action":               "compute.destroyed",
				"state":                "SUSPENDED",
				"execution_generation": sess.ExecutionGeneration(),
				"released_sandboxes":   releaseIDs,
			})
			if err := appendRuntimeEvent(ctx, r, tenantID, sessionID, "", "", nextVersion, "sandbox.state_changed", runtimeevent.SourceAgentRuntime, runtimeevent.Internal, payload, now); err != nil {
				return err
			}
			statePayload, _ := json.Marshal(map[string]any{"state": "SUSPENDED", "execution_generation": sess.ExecutionGeneration()})
			if err := appendRuntimeEvent(ctx, r, tenantID, sessionID, "", "", nextVersion, "session.state_changed", runtimeevent.SourceAgentRuntime, runtimeevent.Internal, statePayload, now); err != nil {
				return err
			}
		}
		return nil
	})
	return releaseIDs, err
}

// ResumeSessionToIdle transitions a SUSPENDED Session back to IDLE so the next
// Execution materializes on fresh replacement compute from the latest signed checkpoint.
func (s *Store) ResumeSessionToIdle(ctx context.Context, tenantID, sessionID primitives.ID, now time.Time) (primitives.ID, error) {
	var headCheckpoint primitives.ID
	err := s.WithinTransaction(ctx, tenantID, func(ctx context.Context, r persistence.Repositories) error {
		sess, err := r.Sessions().GetForUpdate(ctx, sessionID)
		if err != nil {
			return err
		}
		tx := r.(*repositories).tx
		var head sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT current_checkpoint_id::text FROM sessions WHERE tenant_id=$1 AND session_id=$2`,
			tenantID, sessionID).Scan(&head); err != nil {
			return err
		}
		if head.Valid {
			headCheckpoint = primitives.ID(head.String)
		}
		if sess.State() == session.Idle || sess.State() == session.Ready {
			return nil
		}
		if sess.State() != session.Suspended {
			return persistence.ErrConflict
		}
		nextVersion := sess.StateVersion() + 1
		if _, err := tx.ExecContext(ctx, `
			UPDATE sessions SET state='IDLE', state_version=$3, updated_at=$4
			WHERE tenant_id=$1 AND session_id=$2`,
			tenantID, sessionID, nextVersion, now); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{
			"action":               "compute.restored",
			"state":                "IDLE",
			"checkpoint_id":        headCheckpoint,
			"execution_generation": sess.ExecutionGeneration(),
		})
		if err := appendRuntimeEvent(ctx, r, tenantID, sessionID, "", "", nextVersion, "sandbox.state_changed", runtimeevent.SourceAgentRuntime, runtimeevent.Internal, payload, now); err != nil {
			return err
		}
		statePayload, _ := json.Marshal(map[string]any{"state": "IDLE", "execution_generation": sess.ExecutionGeneration()})
		return appendRuntimeEvent(ctx, r, tenantID, sessionID, "", "", nextVersion, "session.state_changed", runtimeevent.SourceAgentRuntime, runtimeevent.Internal, statePayload, now)
	})
	return headCheckpoint, err
}

// RecordSessionHeadCheckpoint stores the newly published signed checkpoint ID on the Session.
func (s *Store) RecordSessionHeadCheckpoint(ctx context.Context, tenantID, sessionID, checkpointID primitives.ID, now time.Time) error {
	return s.WithinTransaction(ctx, tenantID, func(ctx context.Context, r persistence.Repositories) error {
		sess, err := r.Sessions().GetForUpdate(ctx, sessionID)
		if err != nil {
			return err
		}
		tx := r.(*repositories).tx
		if _, err := tx.ExecContext(ctx, `
			UPDATE sessions SET current_checkpoint_id=$3, updated_at=$4
			WHERE tenant_id=$1 AND session_id=$2`,
			tenantID, sessionID, checkpointID, now); err != nil {
			return err
		}
		ver := sess.StateVersion()
		if ver == 0 {
			ver = 1
		}
		payload, _ := json.Marshal(map[string]any{"checkpoint_id": checkpointID})
		return appendRuntimeEvent(ctx, r, tenantID, sessionID, "", "", ver, "checkpoint.committed", runtimeevent.SourceAgentRuntime, runtimeevent.Confidential, payload, now)
	})
}
