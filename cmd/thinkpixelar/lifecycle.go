package main

import (
	"context"
	"time"

	httpadapter "github.com/bdobrica/ThinkPixelAR/internal/adapters/http"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	agentdhost "github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/host"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type runtimeLifecycle struct {
	worker *runtimeWorker
	agentd *agentdhost.Host
}

var _ httpadapter.SessionLifecycle = (*runtimeLifecycle)(nil)

func (l *runtimeLifecycle) ListSessions(ctx context.Context, caller sessions.Caller, limit int) ([]postgres.SessionSummary, error) {
	if caller.TenantID != l.worker.tenant {
		return nil, persistence.ErrNotFound
	}
	return l.worker.store.ListSessions(ctx, caller.TenantID, limit)
}

func (l *runtimeLifecycle) GetSession(ctx context.Context, caller sessions.Caller, id primitives.ID) (postgres.SessionSummary, []postgres.ExecutionSummary, error) {
	if caller.TenantID != l.worker.tenant {
		return postgres.SessionSummary{}, nil, persistence.ErrNotFound
	}
	return l.worker.store.GetSessionSummary(ctx, caller.TenantID, id)
}

func (l *runtimeLifecycle) SuspendSession(ctx context.Context, caller sessions.Caller, id primitives.ID) (postgres.SessionSummary, error) {
	if caller.TenantID != l.worker.tenant {
		return postgres.SessionSummary{}, persistence.ErrNotFound
	}
	releaseIDs, err := l.worker.store.MarkSessionComputeDestroyed(ctx, caller.TenantID, id, time.Now().UTC())
	if err != nil {
		return postgres.SessionSummary{}, err
	}
	if l.agentd != nil {
		for _, sbid := range releaseIDs {
			_ = l.agentd.ReconcileRelease(ctx, caller.TenantID, sbid)
		}
		l.worker.releaseCompute(ctx, l.agentd)
	}
	summary, _, err := l.worker.store.GetSessionSummary(ctx, caller.TenantID, id)
	return summary, err
}

func (l *runtimeLifecycle) ResumeSession(ctx context.Context, caller sessions.Caller, id primitives.ID) (postgres.SessionSummary, error) {
	if caller.TenantID != l.worker.tenant {
		return postgres.SessionSummary{}, persistence.ErrNotFound
	}
	if _, err := l.worker.store.ResumeSessionToIdle(ctx, caller.TenantID, id, time.Now().UTC()); err != nil {
		return postgres.SessionSummary{}, err
	}
	summary, _, err := l.worker.store.GetSessionSummary(ctx, caller.TenantID, id)
	return summary, err
}
