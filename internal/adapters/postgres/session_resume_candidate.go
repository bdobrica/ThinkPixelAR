package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	app "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
)

// RetireResumeProbe records exact owned-compute absence before the local demo
// transfers the restored claims. It preserves the immutable restore result.
func (s *SessionResumes) RetireResumeProbe(ctx context.Context, r app.ResumeRequest, remove func(context.Context, app.ResumeIntent, app.ResumeObservation) error) error {
	if r.Validate() != nil || remove == nil || s.access(ctx, r) != nil {
		return workspace.ErrUnavailable
	}
	return s.transaction(ctx, r.Caller.TenantID, r.SessionID, func(tx *sql.Tx, v resumeSession) error {
		i, result, err := resumeLoad(ctx, tx, r)
		if err != nil {
			return err
		}
		var raw []byte
		var retired bool
		if err = tx.QueryRowContext(ctx, `SELECT observation,compute_retired_at IS NOT NULL FROM session_resume_operations
			WHERE tenant_id=$1 AND operation_id=$2 FOR UPDATE`, r.Caller.TenantID, r.OperationID).Scan(&raw, &retired); err != nil {
			return err
		}
		if retired {
			return nil
		}
		if result.State != i.TargetState || v.state != result.State || v.generation != result.Generation ||
			v.current != "" || v.version != result.Version || v.head != string(r.CheckpointID) {
			return workspace.ErrConflict
		}
		var checked bool
		if err = tx.QueryRowContext(ctx, `SELECT state='ATTACHED' AND current_attachment_id=$3 AND current_workspace_generation_id=$4
			FROM workspaces WHERE tenant_id=$1 AND workspace_id=$2 FOR UPDATE`,
			r.Caller.TenantID, i.WorkspaceID, i.AttachmentID, i.WorkspaceGenerationID).Scan(&checked); err != nil || !checked {
			return workspace.ErrIntegrity
		}
		var o app.ResumeObservation
		if json.Unmarshal(raw, &o) != nil || o.Validate() != nil || s.policy(ctx, cloneResume(i)) != nil {
			return workspace.ErrIntegrity
		}
		if err = remove(ctx, i, o); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE session_resume_operations SET compute_retired_at=clock_timestamp()
			WHERE tenant_id=$1 AND operation_id=$2`, r.Caller.TenantID, r.OperationID)
		return err
	})
}

// WithResumeCandidate serializes bounded infrastructure mutations with close,
// failure, publication and other resume workers. A point-in-time fence before a
// provider call is insufficient: cleanup must not overtake an in-flight create.
// The callback must honor ctx, return only after its provider call has ended,
// and must not call back into the database. Ambiguous results retain the journal.
func (s *SessionResumes) WithResumeCandidate(ctx context.Context, i app.ResumeIntent, cleanup bool, fn func(context.Context) error) error {
	if fn == nil || i.Request.Validate() != nil {
		return workspace.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if !cleanup && s.access(ctx, i.Request) != nil {
		return workspace.ErrUnavailable
	}
	return s.transaction(ctx, i.Request.Caller.TenantID, i.Request.SessionID, func(tx *sql.Tx, v resumeSession) error {
		saved, result, err := resumeLoad(ctx, tx, i.Request)
		if err != nil {
			return err
		}
		if saved.Digest() != i.Digest() {
			return workspace.ErrIntegrity
		}
		if cleanup {
			if result.State != "DEGRADED" {
				return workspace.ErrConflict
			}
		} else {
			if result.State != "RESUMING" || !time.Now().Before(i.Deadline) {
				return workspace.ErrConflict
			}
			if err = s.fence(ctx, tx, i, v); err != nil {
				return err
			}
			if s.policy(ctx, cloneResume(i)) != nil {
				return workspace.ErrUnavailable
			}
		}
		return fn(ctx)
	})
}
