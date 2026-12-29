// Package agentd owns sandbox-local supervisor startup. It has no authority or
// Kubernetes dependency; all configuration is untrusted until AR binds it.
package agentd

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/protocol"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
)

const BootstrapRoot = "/run/thinkpixel/bootstrap"
const MaxConfigBytes = 64 << 10

var ErrConfig = errors.New("agentd configuration rejected")
var restoreDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var modelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

type HarnessConfig struct {
	Argv             []string `json:"argv"`
	WorkingDirectory string   `json:"working_directory"`
	StartTimeoutMS   uint32   `json:"start_timeout_ms"`
	StopGraceMS      uint32   `json:"stop_grace_ms"`
	KillWaitMS       uint32   `json:"kill_wait_ms"`
}

// Config contains only non-secret startup metadata. Transport material is read
// separately from fixed bootstrap files by the authenticated transport adapter.
type Config struct {
	ControlDeadlineUnixMS int64                  `json:"control_deadline_unix_ms,omitempty"`
	Version               uint32                 `json:"version"`
	Endpoint              string                 `json:"endpoint"`
	ServerName            string                 `json:"server_name"`
	Binding               *agentdv1.Binding      `json:"binding"`
	BuildDigest           string                 `json:"build_digest"`
	AdapterKind           string                 `json:"adapter_kind"`
	AdapterDigest         string                 `json:"adapter_digest"`
	Protocol              *agentdv1.VersionRange `json:"protocol"`
	Capabilities          []string               `json:"capabilities"`
	RequiredCapabilities  []string               `json:"required_capabilities"`
	Limits                *agentdv1.Limits       `json:"limits"`
	Harness               HarnessConfig          `json:"harness"`
	ModelEndpoint         string                 `json:"model_endpoint,omitempty"`
	Model                 string                 `json:"model,omitempty"`
	ModelCA               string                 `json:"model_ca,omitempty"`
	MCPEndpoint           string                 `json:"mcp_endpoint,omitempty"`
	MCPRequestTimeoutMS   uint32                 `json:"mcp_request_timeout_ms,omitempty"`
	MCPFramingTimeoutMS   uint32                 `json:"mcp_framing_timeout_ms,omitempty"`
	MCPSetupTimeoutMS     uint32                 `json:"mcp_setup_timeout_ms,omitempty"`
	CheckpointExport      bool                   `json:"checkpoint_export,omitempty"`
	WorkspaceFile         string                 `json:"workspace_file,omitempty"`
	Restore               *RestorePin            `json:"restore,omitempty"`
}

// RestorePin names no path and carries no vendor content or credential. The
// supervisor only reads the fixed restore files on the verified state mount.
type RestorePin struct {
	ThreadID        string `json:"thread_id"`
	RolloutSHA256   string `json:"rollout_sha256"`
	WorkspaceDigest string `json:"workspace_digest"`
}

// DecodeConfig rejects duplicate keys, unknown fields, trailing values, nulls
// and excessive nesting before applying semantic validation. Errors are closed.
func DecodeConfig(raw []byte) (Config, error) {
	fail := Config{}
	if len(raw) == 0 || len(raw) > MaxConfigBytes {
		return fail, ErrConfig
	}
	check := json.NewDecoder(bytes.NewReader(raw))
	if jsonValue(check, 0) != nil {
		return fail, ErrConfig
	}
	if _, err := check.Token(); err != io.EOF {
		return fail, ErrConfig
	}
	var c Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&c) != nil || c.Validate() != nil {
		return fail, ErrConfig
	}
	return c, nil
}
func (c Config) Validate() error {
	if c.Version != 1 || c.ControlDeadlineUnixMS < 0 {
		return ErrConfig
	}
	if _, err := workspace.ArtifactFilename(c.WorkspaceFile); err != nil || c.WorkspaceFile != "" && !(c.CheckpointExport || c.Restore != nil) {
		return ErrConfig
	}
	if c.ModelEndpoint != "" || slices.Contains(c.Capabilities, control.ModelCapability) {
		model, err := url.Parse(c.ModelEndpoint)
		if !modelName.MatchString(c.Model) || err != nil || len(c.ModelEndpoint) > 512 || model.Scheme != "https" || !dnsName(model.Hostname()) ||
			net.ParseIP(model.Hostname()) != nil || model.User != nil || model.Path != "/v1" || model.RawPath != "" ||
			model.RawQuery != "" || model.ForceQuery || strings.Contains(c.ModelEndpoint, "#") ||
			!slices.Contains(c.RequiredCapabilities, control.ModelCapability) || !slices.Contains(c.RequiredCapabilities, control.TurnCapability) {
			return ErrConfig
		}
		if len(c.ModelCA) > 8192 || c.ModelCA != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(c.ModelCA)) {
			return ErrConfig
		}
	} else if c.Model != "" || c.ModelCA != "" || c.CheckpointExport || c.Restore != nil {
		return ErrConfig
	}
	for _, ms := range []uint32{c.MCPRequestTimeoutMS, c.MCPFramingTimeoutMS, c.MCPSetupTimeoutMS} {
		if ms != 0 && (c.MCPEndpoint == "" || ms < 1000 || int64(ms) > (2*time.Minute).Milliseconds()) {
			return ErrConfig
		}
	}
	if c.MCPEndpoint != "" || slices.Contains(c.Capabilities, control.MCPCapability) {
		mcp, err := url.Parse(c.MCPEndpoint)
		if err != nil || len(c.MCPEndpoint) > 512 || mcp.Scheme != "https" || !dnsName(mcp.Hostname()) || net.ParseIP(mcp.Hostname()) != nil || mcp.User != nil || mcp.Path != "/mcp" || mcp.RawPath != "" || mcp.RawQuery != "" || mcp.ForceQuery || strings.Contains(c.MCPEndpoint, "#") ||
			c.ModelEndpoint == "" || !slices.Contains(c.RequiredCapabilities, control.MCPCapability) {
			return ErrConfig
		}
	}
	if c.Restore != nil && (c.CheckpointExport || c.Binding == nil || c.Binding.SessionGeneration != 2 || !codex.ValidThreadID(c.Restore.ThreadID) ||
		!restoreDigest.MatchString(c.Restore.RolloutSHA256) || !restoreDigest.MatchString(strings.TrimPrefix(c.Restore.WorkspaceDigest, "sha256:")) ||
		!strings.HasPrefix(c.Restore.WorkspaceDigest, "sha256:")) {
		return ErrConfig
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(c.Endpoint, "#") || strings.HasSuffix(u.Host, ":") || u.Fragment != "" || u.RawPath != "" || u.Path != "" || u.Hostname() != c.ServerName || !dnsName(c.ServerName) || net.ParseIP(c.ServerName) != nil {
		return ErrConfig
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return ErrConfig
		}
	}
	// Reuse version/identity/capability/limit validation with a synthetic challenge.
	// This performs no authentication and is never used as a transport proof.
	nonce := make([]byte, 32)
	h := &agentdv1.Hello{Versions: c.Protocol, Binding: c.Binding, Challenge: nonce, BuildDigest: c.BuildDigest, AdapterKind: c.AdapterKind, AdapterDigest: c.AdapterDigest, SupportedCapabilities: c.Capabilities, RequiredCapabilities: c.RequiredCapabilities, Limits: c.Limits}
	e := protocol.Expected{Binding: c.Binding, Challenge: nonce, BuildDigest: c.BuildDigest, AdapterKind: c.AdapterKind, AdapterDigest: c.AdapterDigest, SupportedCapabilities: c.Capabilities, RequiredCapabilities: c.RequiredCapabilities, Limits: c.Limits}
	if c.Binding == nil {
		return ErrConfig
	}
	if _, err := protocol.Negotiate(h, e, c.Binding.SandboxBindingId, 1); err != nil {
		return ErrConfig
	}
	hc := c.Harness
	if len(hc.Argv) == 0 || len(hc.Argv) > 32 || hc.WorkingDirectory != "/workspace" || hc.StartTimeoutMS == 0 || hc.StartTimeoutMS > 60000 || hc.StopGraceMS == 0 || hc.StopGraceMS > 30000 || hc.KillWaitMS == 0 || hc.KillWaitMS > 5000 {
		return ErrConfig
	}
	exe := hc.Argv[0]
	if path.Clean(exe) != exe || (!strings.HasPrefix(exe, "/usr/bin/") && !strings.HasPrefix(exe, "/usr/local/bin/")) {
		return ErrConfig
	}
	switch path.Base(exe) {
	case "sh", "bash", "dash", "ash", "zsh", "ksh", "fish", "env", "cmd", "powershell", "pwsh":
		return ErrConfig
	}
	total := 0
	for _, arg := range hc.Argv {
		if len(arg) > 4096 || strings.ContainsAny(arg, "\x00\r\n") {
			return ErrConfig
		}
		total += len(arg)
	}
	if total > 16<<10 {
		return ErrConfig
	}
	return nil
}
func dnsName(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}
func jsonValue(d *json.Decoder, depth int) error {
	if depth > 12 {
		return ErrConfig
	}
	t, err := d.Token()
	if err != nil || t == nil {
		return ErrConfig
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			s, ok := key.(string)
			if err != nil || !ok || s != strings.ToLower(s) || seen[s] {
				return ErrConfig
			}
			seen[s] = true
			if jsonValue(d, depth+1) != nil {
				return ErrConfig
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return ErrConfig
		}
	case '[':
		for d.More() {
			if jsonValue(d, depth+1) != nil {
				return ErrConfig
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return ErrConfig
		}
	default:
		return ErrConfig
	}
	return nil
}
