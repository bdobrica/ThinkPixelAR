package http

import (
	"context"
	"encoding/json"
	"errors"
	stdhttp "net/http"
	"strconv"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type SessionLifecycle interface {
	ListSessions(ctx context.Context, caller sessions.Caller, limit int) ([]postgres.SessionSummary, error)
	GetSession(ctx context.Context, caller sessions.Caller, id primitives.ID) (postgres.SessionSummary, []postgres.ExecutionSummary, error)
	SuspendSession(ctx context.Context, caller sessions.Caller, id primitives.ID) (postgres.SessionSummary, error)
	ResumeSession(ctx context.Context, caller sessions.Caller, id primitives.ID) (postgres.SessionSummary, error)
}

func listSessions(lifecycle SessionLifecycle, authenticate SessionAuthentication) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if authenticate == nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		caller, err := authenticate(r)
		if err != nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		if lifecycle == nil {
			writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			return
		}
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 100 {
				writeProblem(w, r, 400, "invalid-request", "Invalid Request")
				return
			}
			limit = parsed
		}
		items, err := lifecycle.ListSessions(r.Context(), caller, limit)
		if err != nil {
			writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			return
		}
		body, _ := json.Marshal(map[string]any{"items": items})
		writeJSON(w, 200, string(body))
	}
}

func getSession(lifecycle SessionLifecycle, authenticate SessionAuthentication) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if authenticate == nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		caller, err := authenticate(r)
		if err != nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		if lifecycle == nil {
			writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			return
		}
		sid, err := primitives.ParseID(r.PathValue("session_id"))
		if err != nil {
			writeProblem(w, r, 400, "invalid-request", "Invalid Request")
			return
		}
		summary, execs, err := lifecycle.GetSession(r.Context(), caller, sid)
		if err != nil {
			if errors.Is(err, persistence.ErrNotFound) {
				writeProblem(w, r, 404, "not-found", "Not Found")
				return
			}
			writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			return
		}
		body, _ := json.Marshal(map[string]any{
			"session":    summary,
			"executions": execs,
		})
		writeJSON(w, 200, string(body))
	}
}

func suspendSession(lifecycle SessionLifecycle, authenticate SessionAuthentication) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if authenticate == nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		caller, err := authenticate(r)
		if err != nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		if lifecycle == nil {
			writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			return
		}
		sid, err := primitives.ParseID(r.PathValue("session_id"))
		if err != nil {
			writeProblem(w, r, 400, "invalid-request", "Invalid Request")
			return
		}
		summary, err := lifecycle.SuspendSession(r.Context(), caller, sid)
		if err != nil {
			switch {
			case errors.Is(err, persistence.ErrNotFound):
				writeProblem(w, r, 404, "not-found", "Not Found")
			case errors.Is(err, persistence.ErrConflict):
				writeProblem(w, r, 409, "conflict", "Conflict")
			default:
				writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			}
			return
		}
		body, _ := json.Marshal(summary)
		writeJSON(w, 200, string(body))
	}
}

func resumeSession(lifecycle SessionLifecycle, authenticate SessionAuthentication) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if authenticate == nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		caller, err := authenticate(r)
		if err != nil {
			writeProblem(w, r, 401, "unauthorized", "Unauthorized")
			return
		}
		if lifecycle == nil {
			writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			return
		}
		sid, err := primitives.ParseID(r.PathValue("session_id"))
		if err != nil {
			writeProblem(w, r, 400, "invalid-request", "Invalid Request")
			return
		}
		summary, err := lifecycle.ResumeSession(r.Context(), caller, sid)
		if err != nil {
			switch {
			case errors.Is(err, persistence.ErrNotFound):
				writeProblem(w, r, 404, "not-found", "Not Found")
			case errors.Is(err, persistence.ErrConflict):
				writeProblem(w, r, 409, "conflict", "Conflict")
			default:
				writeProblem(w, r, 503, "temporarily-unavailable", "Service Unavailable")
			}
			return
		}
		body, _ := json.Marshal(summary)
		writeJSON(w, 200, string(body))
	}
}
