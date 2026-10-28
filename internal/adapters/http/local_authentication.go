package http

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	stdhttp "net/http"
	"strings"
	"time"

	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/config"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/clock"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

var errLocalAuthentication = errors.New("local API authentication failed")

// NewLocalAuthentication constructs the explicit standalone demo identity
// boundary. Disabled mode keeps application routes unauthenticated (denied).
// This is never a fallback for unavailable OIDC, AG or gateway authentication.
func NewLocalAuthentication(cfg config.Config, c clock.Clock) (SessionAuthentication, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Authentication.Mode == config.AuthenticationDisabled {
		return nil, nil
	}
	if c == nil {
		return nil, errors.New("local authentication requires a clock")
	}
	a := cfg.Authentication
	expires, _ := time.Parse(time.RFC3339, a.ExpiresAt) // validated above
	now := c.Now()
	if !expires.After(now) || expires.After(now.Add(24*time.Hour)) {
		return nil, errors.New("local authentication expiry must be in the next 24 hours")
	}
	expected := sha256.Sum256([]byte(a.Token.Reveal()))
	// Domain separation and explicit field boundaries prevent identity collisions.
	// Token rotation preserves identity; neither the token nor its digest is sent
	// to application services or persisted as caller identity.
	identity, _ := json.Marshal([]string{"thinkpixelar-local-api.v1", a.TenantID, a.Subject})
	principal := sha256.Sum256(identity)
	caller := sessions.Caller{TenantID: primitives.ID(a.TenantID), PrincipalDigest: "sha256:" + hex.EncodeToString(principal[:])}
	return func(r *stdhttp.Request) (sessions.Caller, error) {
		deny := func() (sessions.Caller, error) { return sessions.Caller{}, errLocalAuthentication }
		if !c.Now().Before(expires) {
			return deny()
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !ip.IsLoopback() {
			return deny()
		}
		values := r.Header.Values("Authorization")
		if len(values) != 1 {
			return deny()
		}
		scheme, token, found := strings.Cut(values[0], " ")
		if !found || !strings.EqualFold(scheme, "Bearer") || len(token) != 43 {
			return deny()
		}
		actual := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(expected[:], actual[:]) != 1 {
			return deny()
		}
		return caller, nil
	}, nil
}
