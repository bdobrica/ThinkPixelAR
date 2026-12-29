package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRuntimeSettingsFileAndEnvironment(t *testing.T) {
	cfg, err := Load(Options{
		FilePath: "settings.json",
		ReadFile: func(string) ([]byte, error) {
			return []byte(`{"runtime":{"mcp_request_timeout":"30s","mcp_framing_timeout":"7s","storage_timeout":"15s","workspace_config_file":"/etc/ar/runtime.json"}}`), nil
		},
		LookupEnv: environment(map[string]string{"TPTG_MCP_REQUEST_TIMEOUT": "40.125s", "THINKPIXELAR_LLMGW_MINT_TIMEOUT": "35s"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Runtime
	if s.WorkspaceConfigFile != "/etc/ar/runtime.json" || s.MCPRequestTimeout.Duration() != 40125*time.Millisecond ||
		s.MCPFramingTimeout.Duration() != 7*time.Second || s.MCPSetupTimeout.Duration() != 5*time.Second ||
		s.StorageTimeout.Duration() != 15*time.Second || s.MintTimeout.Duration() != 35*time.Second {
		t.Fatalf("unexpected runtime settings: %+v", s)
	}
	for _, invalid := range []string{"", "999ms", "1.0001s", "120001ms"} {
		if _, err := Load(Options{LookupEnv: environment(map[string]string{"TPTG_MCP_REQUEST_TIMEOUT": invalid})}); err == nil {
			t.Errorf("accepted invalid dispatch budget %q", invalid)
		}
	}
}

func TestExtendedConfigFileAndEnvironmentParity(t *testing.T) {
	approval := `{"runtime_id":"rt-1","agent_id":"ag-1","agent_version_id":"v1","manifest":{},"manifest_digest":"sha256:00","profile":{},"profile_digest":"sha256:00","implementation":{},"policy_digest":"sha256:00","qualification_digest":"sha256:00"}`
	token := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	file := `{
		"environment": "development",
		"logging": {"level": "warn"},
		"http": {
			"listen_address": "127.0.0.1:8080",
			"stream_poll_interval": "2s",
			"stream_heartbeat_interval": "20s",
			"stream_write_timeout": "8s",
			"stream_query_timeout": "12s",
			"stream_lifetime": "20m"
		},
		"database": {
			"url": "postgres://user:pass@db/ar",
			"max_open_conns": 16,
			"max_idle_conns": 6
		},
		"authentication": {
			"mode": "local",
			"token": "` + token + `",
			"tenant_id": "018bcfe5-6800-7000-8000-000000000001",
			"subject": "operator",
			"expires_at": "2030-01-01T00:00:00Z"
		},
		"kubernetes": {
			"mode": "development",
			"kubeconfig": "/etc/ar/kubeconfig",
			"context": "homelab",
			"namespace": "sandbox-file",
			"api_timeout": "20s",
			"qps": 25,
			"burst": 60
		},
		"runtime": {
			"work_poll_interval": "2s",
			"ag_heartbeat_interval": "15s",
			"local_grant_duration": "5m",
			"local_max_grant_duration": "30m",
			"harness_stop_grace": "1500ms",
			"harness_kill_wait": "1500ms",
			"cleanup_interval": "10s",
			"cleanup_budget": "12s",
			"cleanup_batch_size": 16,
			"agentd_max_connections": 12,
			"llmgw_rate_limit_per_minute": 24
		}
	}`
	cfg, err := Load(Options{
		FilePath: "config.json",
		ReadFile: func(path string) ([]byte, error) {
			switch path {
			case "config.json":
				return []byte(file), nil
			case "sessions.json":
				return []byte(approval), nil
			default:
				return nil, errors.New("unexpected file")
			}
		},
		LookupEnv: environment(map[string]string{
			EnvLogLevel:                                "debug",
			EnvDatabaseMaxOpenConns:                    "20",
			EnvDatabaseMaxIdleConns:                    "10",
			EnvStreamQueryTimeout:                      "15s",
			EnvKubernetesNamespace:                     "sandbox-env",
			EnvKubernetesQPS:                           "40",
			EnvLocalSessionsFile:                       "sessions.json",
			"THINKPIXELAR_AG_HEARTBEAT_INTERVAL":       "12s",
			"THINKPIXELAR_AGENTD_MAX_CONNECTIONS":      "16",
			"THINKPIXELAR_LLMGW_RATE_LIMIT_PER_MINUTE": "30",
		}),
	})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Logging.Level != LogLevelDebug {
		t.Fatalf("Logging.Level = %q", cfg.Logging.Level)
	}
	if cfg.Database.MaxOpenConns != 20 || cfg.Database.MaxIdleConns != 10 {
		t.Fatalf("Database pool = %+v", cfg.Database)
	}
	if cfg.HTTP.StreamPollInterval.Duration() != 2*time.Second || cfg.HTTP.StreamQueryTimeout.Duration() != 15*time.Second || cfg.HTTP.StreamLifetime.Duration() != 20*time.Minute {
		t.Fatalf("HTTP stream = %+v", cfg.HTTP)
	}
	kc, err := cfg.KubernetesConfig()
	if err != nil || kc.Namespace != "sandbox-env" || kc.Kubeconfig != "/etc/ar/kubeconfig" || kc.Context != "homelab" || kc.APITimeout != 20*time.Second || kc.QPS != 40 || kc.Burst != 60 {
		t.Fatalf("Kubernetes = %+v, err = %v", kc, err)
	}
	if cfg.LocalSessions == nil || cfg.LocalSessions.RuntimeID != "rt-1" {
		t.Fatalf("LocalSessions = %+v", cfg.LocalSessions)
	}
	r := cfg.Runtime
	if r.WorkPollInterval.Duration() != 2*time.Second || r.AGHeartbeatInterval.Duration() != 12*time.Second ||
		r.LocalGrantDuration.Duration() != 5*time.Minute || r.LocalMaxGrantDuration.Duration() != 30*time.Minute ||
		r.HarnessStopGrace.Duration() != 1500*time.Millisecond || r.HarnessKillWait.Duration() != 1500*time.Millisecond ||
		r.CleanupInterval.Duration() != 10*time.Second || r.CleanupBudget.Duration() != 12*time.Second ||
		r.CleanupBatchSize != 16 || r.AgentdMaxConnections != 16 || r.LLMGWRateLimitPerMinute != 30 {
		t.Fatalf("Runtime = %+v", r)
	}
	for name, env := range map[string]map[string]string{
		"invalid log level":          {EnvLogLevel: "trace"},
		"idle exceeds open":          {EnvDatabaseMaxOpenConns: "4", EnvDatabaseMaxIdleConns: "5"},
		"harness stop+kill too high": {"THINKPIXELAR_HARNESS_STOP_GRACE": "3s", "THINKPIXELAR_HARNESS_KILL_WAIT": "2s"},
		"local max below default":    {"THINKPIXELAR_LOCAL_GRANT_DURATION": "20m", "THINKPIXELAR_LOCAL_MAX_GRANT_DURATION": "10m"},
		"invalid rate limit":         {"THINKPIXELAR_LLMGW_RATE_LIMIT_PER_MINUTE": "0"},
		"invalid max connections":    {"THINKPIXELAR_AGENTD_MAX_CONNECTIONS": "0"},
		"invalid stream query":       {EnvStreamQueryTimeout: "500ms"},
	} {
		if _, err := Load(Options{LookupEnv: environment(env)}); err == nil {
			t.Errorf("%s: accepted invalid configuration", name)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	config, err := Load(Options{LookupEnv: environment(nil)})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if config.Environment != EnvironmentDevelopment {
		t.Fatalf("Environment = %q", config.Environment)
	}
	if config.HTTP.ListenAddress != "127.0.0.1:8080" {
		t.Fatalf("ListenAddress = %q", config.HTTP.ListenAddress)
	}
	if config.HTTP.ReadHeaderTimeout.Duration() != 5*time.Second {
		t.Fatalf("ReadHeaderTimeout = %v", config.HTTP.ReadHeaderTimeout.Duration())
	}
	if config.Database.URL.IsSet() {
		t.Fatal("database URL unexpectedly set")
	}
}

func TestLoadFileThenEnvironment(t *testing.T) {
	const fileSecret = "postgres://file-user:file-password@db/ar"
	const envSecret = "postgres://env-user:env-password@db/ar"
	file := `{
		"environment": "production",
		"http": {
			"listen_address": "0.0.0.0:9090",
			"read_header_timeout": "3s",
			"read_timeout": "20s",
			"write_timeout": "21s",
			"idle_timeout": "1m",
			"shutdown_timeout": "15s"
		},
		"database": {"url": "` + fileSecret + `"}
	}`

	config, err := Load(Options{
		FilePath: "config.json",
		ReadFile: func(path string) ([]byte, error) {
			if path != "config.json" {
				t.Fatalf("ReadFile path = %q", path)
			}
			return []byte(file), nil
		},
		LookupEnv: environment(map[string]string{
			EnvListenAddress: "[::]:8081",
			EnvReadTimeout:   "9s",
			EnvDatabaseURL:   envSecret,
		}),
	})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if config.HTTP.ListenAddress != "[::]:8081" {
		t.Fatalf("ListenAddress = %q", config.HTTP.ListenAddress)
	}
	if config.HTTP.ReadTimeout.Duration() != 9*time.Second {
		t.Fatalf("ReadTimeout = %v", config.HTTP.ReadTimeout.Duration())
	}
	if config.HTTP.WriteTimeout.Duration() != 21*time.Second {
		t.Fatalf("WriteTimeout = %v", config.HTTP.WriteTimeout.Duration())
	}
	if config.Database.URL.Reveal() != envSecret {
		t.Fatal("environment did not replace file secret")
	}
	if strings.Contains(fmt.Sprintf("%v %#v", config.Database.URL, config.Database.URL), envSecret) {
		t.Fatal("formatted secret leaked")
	}
}

func TestLoadConfigFileFromEnvironment(t *testing.T) {
	var readPath string
	_, err := Load(Options{
		LookupEnv: environment(map[string]string{EnvConfigFile: "operator.json"}),
		ReadFile: func(path string) ([]byte, error) {
			readPath = path
			return []byte(`{}`), nil
		},
	})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if readPath != "operator.json" {
		t.Fatalf("ReadFile path = %q", readPath)
	}
}

func TestLoadRejectsInvalidInputsWithoutLeakingSecret(t *testing.T) {
	tests := map[string]Options{
		"unknown file field": {
			FilePath: "config.json",
			ReadFile: func(string) ([]byte, error) {
				return []byte(`{"unexpected":"value"}`), nil
			},
			LookupEnv: environment(nil),
		},
		"trailing file data": {
			FilePath:  "config.json",
			ReadFile:  func(string) ([]byte, error) { return []byte(`{} {}`), nil },
			LookupEnv: environment(nil),
		},
		"oversized file": {
			FilePath: "config.json",
			ReadFile: func(string) ([]byte, error) {
				return make([]byte, maxConfigFileBytes+1), nil
			},
			LookupEnv: environment(nil),
		},
		"invalid environment duration": {
			LookupEnv: environment(map[string]string{EnvReadTimeout: "not-a-duration"}),
		},
		"zero duration": {
			LookupEnv: environment(map[string]string{EnvReadTimeout: "0s"}),
		},
		"unknown environment": {
			LookupEnv: environment(map[string]string{EnvEnvironment: "staging"}),
		},
		"invalid database URL": {
			LookupEnv: environment(map[string]string{EnvDatabaseURL: "https://db.example/ar"}),
		},
	}

	for name, options := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Load(options)
			if err == nil {
				t.Fatal("Load() error = nil")
			}
		})
	}

	const secret = "do-not-print-this-password"
	_, err := Load(Options{
		FilePath: "config.json",
		ReadFile: func(string) ([]byte, error) {
			return nil, errors.New("read failed")
		},
		LookupEnv: environment(map[string]string{EnvDatabaseURL: secret}),
	})
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("unsafe error = %v", err)
	}
}

func TestProductionValidationFailsClosed(t *testing.T) {
	tests := map[string]map[string]string{
		"loopback listener": {
			EnvEnvironment: string(EnvironmentProduction),
			EnvDatabaseURL: "postgres://user:password@db/ar",
		},
		"missing database": {
			EnvEnvironment:   string(EnvironmentProduction),
			EnvListenAddress: "0.0.0.0:8080",
		},
	}
	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(Options{LookupEnv: environment(values)}); err == nil {
				t.Fatal("Load() error = nil")
			}
		})
	}
}

func TestSecretJSONAndExactValueRedaction(t *testing.T) {
	const secret = "postgres://user:unique-canary@db/ar"
	config := Default()
	config.Database.URL = NewSecret(secret)

	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), secret) || !strings.Contains(string(encoded), "[REDACTED]") {
		t.Fatalf("unsafe JSON = %s", encoded)
	}

	redacted := config.RedactText("connection failed for " + secret + ": unique-canary")
	if strings.Contains(redacted, secret) || strings.Contains(redacted, "unique-canary") || redacted != "connection failed for [REDACTED]: [REDACTED]" {
		t.Fatalf("RedactText() = %q", redacted)
	}
}

func environment(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}
