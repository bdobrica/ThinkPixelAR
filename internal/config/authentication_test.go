package config

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func localAuthenticationConfig() Config {
	c := Default()
	c.Authentication = AuthenticationConfig{
		Mode:      AuthenticationLocal,
		Token:     NewSecret(base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))),
		TenantID:  "018bcfe5-6800-7000-8000-000000000001",
		Subject:   "demo-operator",
		ExpiresAt: "2026-10-28T12:00:00Z",
	}
	return c
}

func TestLocalAuthenticationConfiguration(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"development":   func(*Config) {},
		"test":          func(c *Config) { c.Environment = EnvironmentTest },
		"ipv6 loopback": func(c *Config) { c.HTTP.ListenAddress = "[::1]:8080" },
	} {
		t.Run(name, func(t *testing.T) {
			c := localAuthenticationConfig()
			change(&c)
			if err := c.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, change := range map[string]func(*Config){
		"production": func(c *Config) {
			c.Environment = EnvironmentProduction
			c.HTTP.ListenAddress = "0.0.0.0:8080"
			c.Database.URL = NewSecret("postgres://db/ar")
		},
		"wildcard":           func(c *Config) { c.HTTP.ListenAddress = ":8080" },
		"ipv6 wildcard":      func(c *Config) { c.HTTP.ListenAddress = "[::]:8080" },
		"remote":             func(c *Config) { c.HTTP.ListenAddress = "192.0.2.1:8080" },
		"dns name":           func(c *Config) { c.HTTP.ListenAddress = "localhost:8080" },
		"implicit mode":      func(c *Config) { c.Authentication.Mode = AuthenticationDisabled },
		"empty mode":         func(c *Config) { c.Authentication.Mode = "" },
		"unknown mode":       func(c *Config) { c.Authentication.Mode = "oidc" },
		"missing token":      func(c *Config) { c.Authentication.Token = Secret{} },
		"short token":        func(c *Config) { c.Authentication.Token = NewSecret("secret") },
		"noncanonical token": func(c *Config) { c.Authentication.Token = NewSecret(strings.Repeat("_", 43)) },
		"invalid tenant":     func(c *Config) { c.Authentication.TenantID = "tenant" },
		"missing subject":    func(c *Config) { c.Authentication.Subject = "" },
		"control subject":    func(c *Config) { c.Authentication.Subject = "operator\n" },
		"oversized subject":  func(c *Config) { c.Authentication.Subject = strings.Repeat("x", 129) },
		"missing expiry":     func(c *Config) { c.Authentication.ExpiresAt = "" },
		"invalid expiry":     func(c *Config) { c.Authentication.ExpiresAt = "tomorrow" },
	} {
		t.Run(name, func(t *testing.T) {
			c := localAuthenticationConfig()
			change(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("unsafe configuration accepted")
			}
		})
	}
}

func TestLocalAuthenticationLoadingAndRedaction(t *testing.T) {
	c := localAuthenticationConfig()
	a := c.Authentication
	// A token alone must never activate authentication.
	if _, err := Load(Options{LookupEnv: environment(map[string]string{EnvAuthenticationToken: a.Token.Reveal()})}); err == nil {
		t.Fatal("implicit local authentication accepted")
	}
	loaded, err := Load(Options{FilePath: "config.json", ReadFile: func(string) ([]byte, error) {
		return []byte(`{"authentication":{"mode":"local","tenant_id":"` + a.TenantID + `","subject":"file-subject","expires_at":"` + a.ExpiresAt + `"}}`), nil
	}, LookupEnv: environment(map[string]string{EnvAuthenticationToken: a.Token.Reveal(), EnvAuthenticationSubject: a.Subject})})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Authentication != a {
		t.Fatal("file and environment did not compose")
	}
	fromEnv, err := Load(Options{LookupEnv: environment(map[string]string{
		EnvAuthenticationMode: a.Mode, EnvAuthenticationToken: a.Token.Reveal(), EnvAuthenticationTenant: a.TenantID,
		EnvAuthenticationSubject: a.Subject, EnvAuthenticationExpires: a.ExpiresAt,
	})})
	if err != nil || fromEnv.Authentication != a {
		t.Fatal("environment loading failed", err)
	}
	encoded, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{string(encoded), fmt.Sprintf("%v %+v %#v", loaded, loaded, loaded), loaded.RedactText("Bearer " + a.Token.Reveal())} {
		if strings.Contains(output, a.Token.Reveal()) || !strings.Contains(output, "[REDACTED]") {
			t.Fatal("credential was not redacted")
		}
	}
}
