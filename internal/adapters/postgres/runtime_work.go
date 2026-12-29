package postgres

import (
	"context"
	"encoding/json"
	"time"

	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/outbox"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

// ClaimRuntimeWork leaves topics owned by other workers untouched.
func (s *Store) ClaimRuntimeWork(ctx context.Context, tenant, owner primitives.ID, topic string, now, expires time.Time) (*outbox.Message, error) {
	var message *outbox.Message
	err := s.WithinTransaction(ctx, tenant, func(ctx context.Context, repo persistence.Repositories) error {
		out, err := repo.Outbox().(*outboxRepository).claimAvailable(ctx, owner, now, expires, 1, &topic)
		if len(out) == 1 {
			message = out[0]
		}
		return err
	})
	return message, err
}

// PublishWorkspaceReady commits the observed WSP-002 boundary, event and outbox
// acknowledgement together. The storage verifier runs before this.
func (s *Store) PublishWorkspaceReady(ctx context.Context, msg *outbox.Message, i sessions.ProvisioningIntent, b session.RuntimeBinding, req workspace.CreateRequest, now time.Time) error {
	return s.WithinTransaction(ctx, msg.TenantID(), func(ctx context.Context, repo persistence.Repositories) error {
		row, err := repo.Sessions().GetForUpdate(ctx, i.SessionID)
		if err != nil {
			return err
		}
		binding := row.Binding()
		if binding.AuthorityMode != b.AuthorityMode || binding.AuthorityNamespace != b.AuthorityNamespace || binding.RuntimeSpecDigest != i.RuntimeDigest || binding.RuntimeProfileDigest != i.ProfileDigest {
			return persistence.ErrConflict
		}
		var proven bool
		kind, ref, root, _, _, err := req.InitialSource()
		if err != nil {
			return err
		}
		err = repo.(*repositories).tx.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM workspaces w JOIN workspace_generations g
			ON g.tenant_id=w.tenant_id AND g.workspace_generation_id=w.current_workspace_generation_id
			WHERE w.tenant_id=$1 AND w.session_id=$2 AND w.workspace_id=$3
			AND w.state='READY' AND w.source_type=$7 AND w.source_reference=$8 AND w.create_operation_id=$4
			AND g.generation=0 AND g.integrity_root=$5 AND w.config_digest=$6)`,
			msg.TenantID(), i.SessionID, i.WorkspaceID, i.WorkspaceOperationID, root, req.ConfigurationDigest, kind, ref).Scan(&proven)
		if err != nil || !proven {
			return persistence.ErrConflict
		}
		version := row.StateVersion()
		if err = row.Transition(session.Ready, version, now); err != nil {
			return err
		}
		if err = repo.Sessions().Update(ctx, row, version); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"state": row.State(), "execution_generation": row.ExecutionGeneration()})
		if err = appendRuntimeEvent(ctx, repo, row.TenantID(), row.ID(), "", "", row.StateVersion(), "session.state_changed", runtimeevent.SourceAgentRuntime, runtimeevent.Internal, payload, now); err != nil {
			return err
		}
		owner, fence := msg.OwnerID(), msg.ClaimFence()
		if err = msg.MarkDelivered(owner, fence, now); err != nil {
			return err
		}
		return repo.Outbox().Update(ctx, msg, fence)
	})
}

func appendRuntimeEvent(ctx context.Context, repo persistence.Repositories, tenant, sid, eid, aid primitives.ID, version uint64, kind runtimeevent.Type, source runtimeevent.Source, classification runtimeevent.Classification, payload []byte, now time.Time) error {
	seq, err := repo.RuntimeEvents().NextSequence(ctx, sid)
	if err != nil {
		return err
	}
	id, err := primitives.NewID(now)
	if err != nil {
		return err
	}
	event, err := runtimeevent.New(id, tenant, sid, eid, aid, seq, version, kind, now, now, source, classification, payload, runtimeevent.Correlation{}, "session-lifetime", nil)
	if err != nil {
		return err
	}
	return repo.RuntimeEvents().Append(ctx, event)
}

func (s *Store) RetryRuntimeWork(ctx context.Context, msg *outbox.Message, now time.Time) error {
	fence := msg.ClaimFence()
	if err := msg.Retry(msg.OwnerID(), fence, now.Add(2*time.Second), "DEMO_WORK_PENDING", now); err != nil {
		return err
	}
	return s.WithinTransaction(ctx, msg.TenantID(), func(ctx context.Context, repo persistence.Repositories) error {
		return repo.Outbox().Update(ctx, msg, fence)
	})
}

func (s *Store) CheckProvisioningWorkspace(ctx context.Context, t primitives.ID, i sessions.ProvisioningIntent, expected session.RuntimeBinding) error {
	return s.WithinTransaction(ctx, t, func(ctx context.Context, repo persistence.Repositories) error {
		row, err := repo.Sessions().Get(ctx, i.SessionID)
		if err != nil {
			return err
		}
		b := row.Binding()
		if row.State() != session.Provisioning || b.AuthorityMode != expected.AuthorityMode || b.AuthorityNamespace != expected.AuthorityNamespace || b.RuntimeSpecDigest != i.RuntimeDigest || b.RuntimeProfileDigest != i.ProfileDigest {
			return persistence.ErrConflict
		}
		return nil
	})
}
