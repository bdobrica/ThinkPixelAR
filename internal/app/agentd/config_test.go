package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../../deploy/agentd/config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestConfigRejectsInvalidInput(t *testing.T) {
	raw := fixture(t)
	if _, err := DecodeConfig(raw); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(map[string]any){
		"unknown":        func(c map[string]any) { c["kubeconfig"] = "CANARY" },
		"version":        func(c map[string]any) { c["version"] = 2 },
		"http":           func(c map[string]any) { c["endpoint"] = "http://ar-transport.example.invalid:8443" },
		"host":           func(c map[string]any) { c["server_name"] = "another.invalid" },
		"ip":             func(c map[string]any) { c["endpoint"] = "https://127.0.0.1"; c["server_name"] = "127.0.0.1" },
		"empty port":     func(c map[string]any) { c["endpoint"] = "https://ar-transport.example.invalid:" },
		"empty query":    func(c map[string]any) { c["endpoint"] = "https://ar-transport.example.invalid?" },
		"empty fragment": func(c map[string]any) { c["endpoint"] = "https://ar-transport.example.invalid#" },
		"userinfo":       func(c map[string]any) { c["endpoint"] = "https://CANARY@ar-transport.example.invalid:8443" },
		"path":           func(c map[string]any) { c["endpoint"] = "https://ar-transport.example.invalid:8443/extra" },
		"port":           func(c map[string]any) { c["endpoint"] = "https://ar-transport.example.invalid:99999" },
		"shell": func(c map[string]any) {
			c["harness"].(map[string]any)["argv"] = []string{"/usr/bin/sh", "-c", "echo CANARY"}
		},
		"relative": func(c map[string]any) { c["harness"].(map[string]any)["argv"] = []string{"harness"} },
		"traversal": func(c map[string]any) {
			c["harness"].(map[string]any)["argv"] = []string{"/usr/bin/../../workspace/tool"}
		},
		"workspace exe": func(c map[string]any) { c["harness"].(map[string]any)["argv"] = []string{"/workspace/tool"} },
		"cwd":           func(c map[string]any) { c["harness"].(map[string]any)["working_directory"] = "/workspace/../state" },
		"timeout":       func(c map[string]any) { c["harness"].(map[string]any)["kill_wait_ms"] = 0 },
		"MCP timeout without MCP": func(c map[string]any) {
			c["mcp_request_timeout_ms"] = 40000
		},
		"limit":   func(c map[string]any) { c["limits"].(map[string]any)["buffered_bytes"] = 16777217 },
		"binding": func(c map[string]any) { c["binding"].(map[string]any)["attempt_id"] = "CANARY" },
	} {
		t.Run(name, func(t *testing.T) {
			var c map[string]any
			if json.Unmarshal(raw, &c) != nil {
				t.Fatal("fixture")
			}
			edit(c)
			bad, _ := json.Marshal(c)
			if _, err := DecodeConfig(bad); err != ErrConfig {
				t.Fatal("invalid configuration accepted", err)
			}
		})
	}
	for _, bad := range [][]byte{nil, bytes.Repeat([]byte{' '}, MaxConfigBytes+1), append(bytes.Clone(raw), raw...), []byte(`{"version":1,"version":1}`), []byte(`{"Version":1}`), []byte(`{"version":null}`), []byte(strings.Repeat("[", 20) + strings.Repeat("]", 20))} {
		if _, err := DecodeConfig(bad); err != ErrConfig {
			t.Fatal("malformed configuration accepted", err)
		}
	}
}
func TestRunRejectsMissingTransportWithoutLoggingConfig(t *testing.T) {
	c, err := DecodeConfig(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	c.Harness.Argv = append(c.Harness.Argv, "CANARY_ARGUMENT")
	var output bytes.Buffer
	if err = Run(context.Background(), c, slog.New(slog.NewJSONHandler(&output, nil))); err == nil {
		t.Fatal("incomplete bootstrap left an idle supervisor")
	}
	if strings.Contains(output.String(), "CANARY") || strings.Contains(output.String(), c.Endpoint) {
		t.Fatal("unsafe telemetry")
	}
}

func TestStartupComparisonUsesConfigurationFields(t *testing.T) {
	c, err := DecodeConfig(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	b := &TransportBootstrap{config: c}
	copy := b.Config()
	if !sameStartupConfig(c, copy) {
		t.Fatal("protobuf clone changed configuration identity")
	}
	copy.Binding.SessionGeneration++
	if sameStartupConfig(c, copy) {
		t.Fatal("changed binding accepted")
	}
	copy = b.Config()
	copy.ControlDeadlineUnixMS++
	if sameStartupConfig(c, copy) {
		t.Fatal("changed lifetime accepted")
	}
}

func TestConfigRoundTripsRestorePin(t *testing.T) {
	c, err := DecodeConfig(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	c.Binding.SessionGeneration = 2
	c.Capabilities = append(c.Capabilities, "codex-thread.v1", "codex-turn.v1", "execution-model-key.v1")
	c.RequiredCapabilities = append(c.RequiredCapabilities, "codex-thread.v1", "codex-turn.v1", "execution-model-key.v1")
	c.ModelEndpoint = "https://gateway.example.invalid:8443/v1"
	c.Model = "approved-codex-model"
	c.MCPEndpoint = "https://tg.example.invalid:8443/mcp"
	c.MCPRequestTimeoutMS = 40000
	c.MCPFramingTimeoutMS = 8000
	c.MCPSetupTimeoutMS = 6000
	c.WorkspaceFile = "review.md"
	c.Capabilities = append(c.Capabilities, "execution-mcp-key.v1")
	c.RequiredCapabilities = append(c.RequiredCapabilities, "execution-mcp-key.v1")
	c.Restore = &RestorePin{
		ThreadID:        "01950000-0000-7000-8000-000000000099",
		RolloutSHA256:   strings.Repeat("a", 64),
		WorkspaceDigest: "sha256:" + strings.Repeat("b", 64),
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeConfig(raw)
	if err != nil {
		t.Fatalf("restore config rejected after marshal: %v", err)
	}
	if got.Restore == nil || *got.Restore != *c.Restore {
		t.Fatalf("restore pin mismatch: got %+v want %+v", got.Restore, c.Restore)
	}
	if got.Model != c.Model || got.WorkspaceFile != c.WorkspaceFile || got.MCPRequestTimeoutMS != 40000 ||
		got.MCPFramingTimeoutMS != 8000 || got.MCPSetupTimeoutMS != 6000 {
		t.Fatal("runtime settings did not survive bootstrap serialization")
	}
}
