package agentd

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
)

// NewProcessesWithCodexRestore configures a fresh supervisor from trusted,
// validated checkpoint content. Start still requires authenticated admission;
// restoration grants no permission to execute a turn. It uses suppressed capture
// and never inherits the previous process's environment or filesystem home.
// This is not a wire configuration field or an arbitrary filesystem import API.
func NewProcessesWithCodexRestore(c Config, state codex.RestoreState) (*Processes, error) {
	p, err := NewProcessesWithCapture(c, nil)
	if err != nil {
		return nil, err
	}
	if !p.codex || !p.createThread {
		return nil, ErrConfig
	}
	if _, err := state.RestorePath(p.config.WorkingDirectory); err != nil {
		return nil, err
	}
	state.Rollout = bytes.Clone(state.Rollout)
	p.restore = &state
	return p, nil
}

// prepareCodex runs only after bootstrap selection and command admission. It
// connects private protocol pipes, not diagnostic capture, to the pinned child.
// Child environment values are constructed here; nothing is inherited from agentd.
func (c *child) prepareCodex() (func(), error) {
	home, err := os.MkdirTemp("/tmp", "thinkpixel-codex-")
	if err != nil {
		return nil, ErrProcess
	}
	c.codexHome = home
	if os.Mkdir(home+"/codex", 0700) != nil {
		_ = c.closeCodex()
		return nil, ErrProcess
	}
	if state := c.owner.restore; state != nil {
		name, err := state.RestorePath(c.owner.config.WorkingDirectory)
		if err == nil {
			name = filepath.Join(home, "codex", name)
			err = os.MkdirAll(filepath.Dir(name), 0700)
			if err == nil {
				err = os.WriteFile(name, state.Rollout, 0600)
			}
		}
		if err != nil {
			_ = c.closeCodex()
			return nil, ErrProcess
		}
		if c.owner.resumeProbe {
			config, err := state.OfflineProviderConfig()
			if err != nil {
				_ = c.closeCodex()
				return nil, err
			}
			if config != "" {
				c.cmd.Args = append(c.cmd.Args, "-c", config)
			}
		}
	}
	in, input, err := os.Pipe()
	if err != nil {
		_ = c.closeCodex()
		return nil, ErrProcess
	}
	output, out, err := os.Pipe()
	if err != nil {
		_ = in.Close()
		_ = input.Close()
		_ = c.closeCodex()
		return nil, ErrProcess
	}
	c.codex = codex.NewClient(input, output)
	c.cmd.Stdin, c.cmd.Stdout = in, out
	c.cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + home + "/codex", "PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	if c.modelKey != "" {
		c.cmd.Env = append(c.cmd.Env, "THINKPIXEL_EXECUTION_MODEL_KEY="+c.modelKey)
		if c.owner.modelCA != "" {
			ca := filepath.Join(home, "gateway-ca.pem")
			if err := os.WriteFile(ca, []byte(c.owner.modelCA), 0600); err != nil {
				_ = in.Close()
				_ = out.Close()
				_ = c.closeCodex()
				return nil, ErrProcess
			}
			c.cmd.Env = append(c.cmd.Env, "CODEX_CA_CERTIFICATE="+ca)
		}
		c.cmd.Args = append(c.cmd.Args,
			"-c", "model="+strconv.Quote(c.owner.model), "-c", `model_provider="thinkpixel"`,
			"-c", `model_providers.thinkpixel.name="ThinkPixelLLMGW"`,
			"-c", "model_providers.thinkpixel.base_url="+strconv.Quote(c.owner.modelEndpoint),
			"-c", `model_providers.thinkpixel.wire_api="responses"`,
			"-c", `model_providers.thinkpixel.env_key="THINKPIXEL_EXECUTION_MODEL_KEY"`,
			"-c", "model_providers.thinkpixel.request_max_retries=0",
			"-c", "model_providers.thinkpixel.stream_max_retries=0",
			"-c", `web_search="disabled"`, "-c", `shell_environment_policy.inherit="none"`)
	}
	if c.mcpToken != "" {
		c.cmd.Env = append(c.cmd.Env, "THINKPIXEL_TG_MCP_TOKEN="+c.mcpToken)
		c.cmd.Args = append(c.cmd.Args,
			"-c", `mcp_servers.thinkpixeltg.command="/usr/local/bin/thinkpixeltg-mcp"`,
			"-c", `mcp_servers.thinkpixeltg.args=["--endpoint",`+strconv.Quote(c.owner.mcpEndpoint)+`]`,
			"-c", `mcp_servers.thinkpixeltg.env_vars=["THINKPIXEL_TG_MCP_TOKEN","CODEX_CA_CERTIFICATE"]`,
			"-c", `mcp_servers.thinkpixeltg.required=true`)
		budgets := []struct {
			name          string
			ms, defaultMS uint32
		}{
			{"TPTG_MCP_REQUEST_TIMEOUT", c.owner.mcpTimeoutMS, 10000},
			{"TPTG_MCP_FRAMING_TIMEOUT", c.owner.mcpFramingMS, 5000},
			{"TPTG_MCP_SETUP_TIMEOUT", c.owner.mcpSetupMS, 5000},
		}
		var total uint32
		for _, setting := range budgets {
			ms := setting.ms
			if ms == 0 {
				ms = setting.defaultMS
			}
			total += ms
			c.cmd.Args = append(c.cmd.Args, "-c", "mcp_servers.thinkpixeltg.env."+setting.name+"="+strconv.Quote((time.Duration(ms)*time.Millisecond).String()))
		}
		// Codex needs a small margin to receive a result from the bridge.
		toolTimeout := max(60, int((total+999)/1000)+1)
		c.cmd.Args = append(c.cmd.Args, "-c", "mcp_servers.thinkpixeltg.tool_timeout_sec="+strconv.Itoa(toolTimeout))
	}
	return func() { _ = in.Close(); _ = out.Close() }, nil
}

func (c *child) closeCodex() error {
	if c.codex != nil {
		c.codex.Close()
	}
	if c.codexHome != "" {
		return os.RemoveAll(c.codexHome)
	}
	return nil
}
