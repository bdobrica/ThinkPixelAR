package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	domain "github.com/bdobrica/ThinkPixelAR/internal/domain/execution"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/idempotency"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/persistence"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	canonical "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

func (c *Creator) prepareGoverned(ctx context.Context, caller Caller, sid primitives.ID, version uint64, request CreateRequest, scope idempotency.Scope, digest string) (authority.Grant, Result, error) {
	run, err := primitives.ParseID(request.RunReference)
	if err != nil {
		return authority.Grant{}, Result{}, ErrInvalid
	}
	var result Result
	var binding session.RuntimeBinding
	var generation uint64
	err = c.store.WithinTransaction(ctx, caller.TenantID, func(ctx context.Context, repos persistence.Repositories) error {
		if c.access(ctx, caller, sid, request) != nil {
			return ErrNotFound
		}
		record, err := repos.Idempotency().Get(ctx, scope)
		if err == nil {
			if record.RequestDigest() != digest {
				return ErrConflict
			}
			payload, ok := record.Response()
			if !ok || record.State() != idempotency.Succeeded || record.NormalizationVersion() != "execution-create-v1" || json.Unmarshal(payload.Payload, &result.View) != nil || result.View.SessionID != sid {
				return ErrUnavailable
			}
			result.Replayed = true
			return nil
		}
		if !errors.Is(err, persistence.ErrNotFound) {
			return ErrUnavailable
		}
		s, err := repos.Sessions().Get(ctx, sid)
		if err != nil {
			return ErrNotFound
		}
		if s.StateVersion() != version || (s.State() != session.Ready && s.State() != session.Idle) {
			return ErrConflict
		}
		binding = s.Binding()
		if binding.AuthorityMode != "THINKPIXEL_AG" {
			return ErrUnsupported
		}
		generation = s.ExecutionGeneration() + 1
		return nil
	})
	if err != nil || result.Replayed {
		return authority.Grant{}, result, err
	}
	g, err := c.governed(ctx, authority.Caller{TenantID: caller.TenantID, PrincipalDigest: caller.PrincipalDigest}, authority.Request{SessionID: sid, SessionVersion: version, Generation: generation, KeyDigest: scope.KeyDigest, RequestDigest: digest, ReplayRecordingDigest: request.ReplayRecordingDigest}, binding, run)
	switch {
	case errors.Is(err, authority.ErrDenied):
		return authority.Grant{}, Result{}, ErrDenied
	case errors.Is(err, authority.ErrConflict):
		return authority.Grant{}, Result{}, ErrConflict
	case err != nil:
		return authority.Grant{}, Result{}, ErrUnavailable
	}
	return g, Result{}, nil
}

func governedEvidence(grant authority.Grant) ([]byte, error) {
	raw, err := json.Marshal(grant)
	if err != nil {
		return nil, err
	}
	return canonical.Transform(raw)
}

// VerifyGovernedBinding checks the immutable admission snapshot. The live lease
// must be checked separately before materialization, dispatch, or reporting.
func VerifyGovernedBinding(e *domain.Execution, s *session.Session) (authority.Grant, error) {
	var g authority.Grant
	b := e.Binding()
	canonicalRaw, err := canonical.Transform(b.AgentEvidence)
	if err != nil || sandbox.Digest(canonicalRaw) != b.AgentEvidenceDigest || b.AgentEvidenceDigest != b.GrantDigest || json.Unmarshal(canonicalRaw, &g) != nil || g.External == nil {
		return authority.Grant{}, ErrInvalidBinding
	}
	encoded, err := governedEvidence(g)
	x := g.External
	if err != nil || !bytes.Equal(canonicalRaw, encoded) || b.AuthorityMode != "THINKPIXEL_AG" || g.Mode != "thinkpixelag" || g.Issuer != b.AuthorityNamespace ||
		g.TenantID != e.TenantID() || s.TenantID() != g.TenantID || g.SessionID != b.SessionID || g.SessionID != s.ID() || g.Generation != b.SessionGeneration || g.SessionVersion == 0 ||
		string(x.RunID) != b.ExternalRunID || b.ExternalRunID != b.AuthorityReference || x.VersionDigest != b.AgentVersionID || x.Fence == 0 || len(x.AdmissionEvidence) == 0 ||
		(x.ReplayRecordingDigest != "" && !digestPattern.MatchString(x.ReplayRecordingDigest)) ||
		!digestPattern.MatchString(g.PrincipalDigest) || !digestPattern.MatchString(g.RequestDigest) || !sameRuntime(g.Runtime, s.Binding()) || b.AgentID != g.Runtime.AgentID || b.AgentVersionID != g.Runtime.AgentVersionID ||
		!e.Deadline().Truncate(time.Microsecond).Equal(g.ExpiresAt.Truncate(time.Microsecond)) || g.IssuedAt.IsZero() || !g.ExpiresAt.After(g.IssuedAt) {
		return authority.Grant{}, ErrInvalidBinding
	}
	for _, id := range []primitives.ID{g.ID, x.RunID, x.LeaseID, x.WorkerID} {
		if _, err := primitives.ParseID(string(id)); err != nil {
			return authority.Grant{}, ErrInvalidBinding
		}
	}
	return g, nil
}
