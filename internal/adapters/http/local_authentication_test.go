package http

import (
	"encoding/base64"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/config"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/clock"
)

func localAuthConfig() (config.Config, time.Time) {
	now := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	c := config.Default()
	c.Authentication = config.AuthenticationConfig{
		Mode:     config.AuthenticationLocal,
		Token:    config.NewSecret(base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))),
		TenantID: "018bcfe5-6800-7000-8000-000000000001", Subject: "demo-operator",
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339),
	}
	return c, now
}

func localAuthRequest(token string) *stdhttp.Request {
	r := httptest.NewRequest("POST", "/v1/sessions", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func TestLocalAuthenticationIdentityAndRotation(t *testing.T) {
	cfg, now := localAuthConfig()
	auth, err := NewLocalAuthentication(cfg, clock.Fixed{Time: now})
	if err != nil {
		t.Fatal(err)
	}
	r := localAuthRequest(cfg.Authentication.Token.Reveal())
	r.Header.Set("X-Tenant-ID", "attacker")
	r.Header.Set("X-User-ID", "attacker")
	r.Header.Set("X-Forwarded-For", "192.0.2.1")
	r.URL.RawQuery = "tenant_id=attacker&subject=attacker"
	r.Body = io.NopCloser(strings.NewReader(`{"tenant_id":"attacker"}`))
	caller, err := auth(r)
	if err != nil || string(caller.TenantID) != cfg.Authentication.TenantID || len(caller.PrincipalDigest) != 71 {
		t.Fatal("operator identity not preserved", err)
	}
	cfg.Authentication.Token = config.NewSecret(base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("b", 32))))
	rotated, err := NewLocalAuthentication(cfg, clock.Fixed{Time: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotated(r); err == nil {
		t.Fatal("retired token accepted")
	}
	r = localAuthRequest(cfg.Authentication.Token.Reveal())
	r.RemoteAddr = "[::1]:12345"
	r.Header.Set("Authorization", "bearer "+cfg.Authentication.Token.Reveal())
	got, err := rotated(r)
	if err != nil || got != caller {
		t.Fatal("token rotation changed stable caller", err)
	}
	for _, field := range []string{"tenant", "subject"} {
		other := cfg
		if field == "tenant" {
			other.Authentication.TenantID = "018bcfe5-6800-7000-8000-000000000002"
		} else {
			other.Authentication.Subject = "another-operator"
		}
		a, err := NewLocalAuthentication(other, clock.Fixed{Time: now})
		if err != nil {
			t.Fatal(err)
		}
		got, err := a(r)
		if err != nil || got.PrincipalDigest == caller.PrincipalDigest {
			t.Fatal("identity collision", field, err)
		}
	}
}

func TestLocalAuthenticationRejectsInvalidRequests(t *testing.T) {
	cfg, now := localAuthConfig()
	auth, err := NewLocalAuthentication(cfg, clock.Fixed{Time: now})
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*stdhttp.Request){
		"missing":          func(r *stdhttp.Request) { r.Header.Del("Authorization") },
		"wrong":            func(r *stdhttp.Request) { r.Header.Set("Authorization", "Bearer "+strings.Repeat("b", 43)) },
		"basic":            func(r *stdhttp.Request) { r.Header.Set("Authorization", "Basic "+cfg.Authentication.Token.Reveal()) },
		"extra whitespace": func(r *stdhttp.Request) { r.Header.Set("Authorization", "Bearer  "+cfg.Authentication.Token.Reveal()) },
		"duplicate":        func(r *stdhttp.Request) { r.Header.Add("Authorization", r.Header.Get("Authorization")) },
		"comma joined":     func(r *stdhttp.Request) { r.Header.Set("Authorization", r.Header.Get("Authorization")+", other") },
		"remote peer spoof": func(r *stdhttp.Request) {
			r.RemoteAddr = "192.0.2.1:12345"
			r.Header.Set("X-Forwarded-For", "127.0.0.1")
		},
		"missing peer": func(r *stdhttp.Request) { r.RemoteAddr = "" },
		"query credential": func(r *stdhttp.Request) {
			r.Header.Del("Authorization")
			r.URL.RawQuery = "access_token=" + cfg.Authentication.Token.Reveal()
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := localAuthRequest(cfg.Authentication.Token.Reveal())
			change(r)
			caller, err := auth(r)
			if err == nil || caller.TenantID != "" || caller.PrincipalDigest != "" {
				t.Fatal("unauthenticated identity returned")
			}
			if strings.Contains(err.Error(), cfg.Authentication.Token.Reveal()) {
				t.Fatal("token leaked")
			}
		})
	}
}

func TestLocalAuthenticationExpiryAndStartup(t *testing.T) {
	cfg, now := localAuthConfig()
	if a, err := NewLocalAuthentication(config.Default(), nil); err != nil || a != nil {
		t.Fatal("default enabled authentication", err)
	}
	if _, err := NewLocalAuthentication(cfg, nil); err == nil {
		t.Fatal("missing clock accepted")
	}
	for _, expires := range []time.Time{now, now.Add(-time.Second), now.Add(24*time.Hour + time.Second)} {
		bad := cfg
		bad.Authentication.ExpiresAt = expires.Format(time.RFC3339)
		if _, err := NewLocalAuthentication(bad, clock.Fixed{Time: now}); err == nil {
			t.Fatal("invalid expiry accepted")
		}
	}
	c := &clock.Fixed{Time: now}
	auth, err := NewLocalAuthentication(cfg, c)
	if err != nil {
		t.Fatal(err)
	}
	r := localAuthRequest(cfg.Authentication.Token.Reveal())
	if _, err := auth(r); err != nil {
		t.Fatal(err)
	}
	c.Time = now.Add(time.Hour)
	if _, err := auth(r); err == nil {
		t.Fatal("expired credential accepted on repeated check")
	}
	cfg.Environment = config.EnvironmentProduction
	if _, err := NewLocalAuthentication(cfg, c); err == nil {
		t.Fatal("production local authentication accepted")
	}
}

func TestLocalAuthenticationOnApplicationRoutes(t *testing.T) {
	cfg, now := localAuthConfig()
	auth, err := NewLocalAuthentication(cfg, clock.Fixed{Time: now})
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(Options{Config: cfg.HTTP, Clock: clock.Fixed{Time: now}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), AuthenticateSession: auth})
	if err != nil {
		t.Fatal(err)
	}
	live := httptest.NewServer(server.Handler())
	defer live.Close()
	for _, route := range []struct{ method, path string }{
		{"POST", "/v1/sessions"}, {"POST", "/v1/sessions/id/executions"},
		{"GET", "/v1/executions/id"}, {"POST", "/v1/executions/id/signals"},
		{"GET", "/v1/sessions/id/events/stream"}, {"GET", "/v1/executions/id/events/stream"},
	} {
		for _, authenticated := range []bool{false, true} {
			r, err := stdhttp.NewRequest(route.method, live.URL+route.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := 401
			if authenticated {
				r.Header.Set("Authorization", "Bearer "+cfg.Authentication.Token.Reveal())
				want = 503
			}
			response, err := live.Client().Do(r)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if err != nil || response.StatusCode != want {
				t.Fatalf("%s %s authenticated=%v: got %d want %d: %s", route.method, route.path, authenticated, response.StatusCode, want, body)
			}
			if strings.Contains(string(body), cfg.Authentication.Token.Reveal()) {
				t.Fatal("credential leaked in response")
			}
		}
	}
}
