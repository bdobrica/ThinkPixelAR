package config

import (
	"encoding/base64"
	"errors"
	"net"
	"regexp"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

const (
	AuthenticationDisabled   = "disabled"
	AuthenticationLocal      = "local"
	EnvAuthenticationMode    = "THINKPIXELAR_AUTH_MODE"
	EnvAuthenticationToken   = "THINKPIXELAR_AUTH_TOKEN"
	EnvAuthenticationTenant  = "THINKPIXELAR_AUTH_TENANT_ID"
	EnvAuthenticationSubject = "THINKPIXELAR_AUTH_SUBJECT"
	EnvAuthenticationExpires = "THINKPIXELAR_AUTH_EXPIRES_AT"
)

// AuthenticationConfig binds one local API credential to an operator-selected
// identity. It does not grant execution authority or configure gateway access.
type AuthenticationConfig struct {
	Mode      string `json:"mode"`
	Token     Secret `json:"token"`
	TenantID  string `json:"tenant_id"`
	Subject   string `json:"subject"`
	ExpiresAt string `json:"expires_at"`
}

var localSubject = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)

func applyAuthenticationEnvironment(c *AuthenticationConfig, lookup func(string) (string, bool)) {
	stringValue(lookup, EnvAuthenticationMode, func(v string) { c.Mode = v })
	stringValue(lookup, EnvAuthenticationToken, func(v string) { c.Token = NewSecret(v) })
	stringValue(lookup, EnvAuthenticationTenant, func(v string) { c.TenantID = v })
	stringValue(lookup, EnvAuthenticationSubject, func(v string) { c.Subject = v })
	stringValue(lookup, EnvAuthenticationExpires, func(v string) { c.ExpiresAt = v })
}

func (c Config) validateAuthentication() error {
	a := c.Authentication
	switch a.Mode {
	case AuthenticationDisabled:
		if a.Token.IsSet() || a.TenantID != "" || a.Subject != "" || a.ExpiresAt != "" {
			return errors.New("disabled authentication must not contain local credentials or identity")
		}
		return nil
	case AuthenticationLocal:
		if c.Environment != EnvironmentDevelopment && c.Environment != EnvironmentTest {
			return errors.New("local authentication requires development or test environment")
		}
	default:
		return errors.New("authentication.mode must be disabled or local")
	}
	host, _, err := net.SplitHostPort(c.HTTP.ListenAddress)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || !ip.IsLoopback() {
		return errors.New("local authentication requires a literal loopback HTTP listener")
	}
	// Require the canonical encoding of 32 random bytes; never synthesize a key.
	token, err := base64.RawURLEncoding.Strict().DecodeString(a.Token.Reveal())
	if err != nil || len(token) != 32 || len(a.Token.Reveal()) != 43 {
		return errors.New("authentication.token must encode 32 random bytes as unpadded base64url")
	}
	if _, err := primitives.ParseID(a.TenantID); err != nil {
		return errors.New("authentication.tenant_id must be a canonical UUIDv7")
	}
	if !localSubject.MatchString(a.Subject) {
		return errors.New("authentication.subject must be a bounded stable identifier")
	}
	if _, err := time.Parse(time.RFC3339, a.ExpiresAt); err != nil {
		return errors.New("authentication.expires_at must be an RFC3339 timestamp")
	}
	return nil
}
