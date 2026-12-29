package config

import (
	"fmt"
	"time"
)

// RuntimeSettings holds operator budgets. These can shorten or bound work
// within a grant, but never extend its deadline or the current lease.
type RuntimeSettings struct {
	WorkspaceConfigFile string   `json:"workspace_config_file,omitempty"`
	AgentdConfigFile    string   `json:"agentd_config_file,omitempty"`
	ProvisionTimeout    Duration `json:"provision_timeout"`
	StorageTimeout      Duration `json:"storage_timeout"`
	FinalizeTimeout     Duration `json:"finalize_timeout"`
	CheckpointTimeout   Duration `json:"checkpoint_timeout"`
	TurnTimeout         Duration `json:"turn_timeout"`
	HarnessStartTimeout Duration `json:"harness_start_timeout"`
	AGRequestTimeout    Duration `json:"ag_request_timeout"`
	MintTimeout         Duration `json:"mint_timeout"`
	RevokeTimeout       Duration `json:"revoke_timeout"`
	ToolCredentialWait  Duration `json:"tool_credential_wait"`
	MCPRequestTimeout   Duration `json:"mcp_request_timeout"`
	MCPFramingTimeout   Duration `json:"mcp_framing_timeout"`
	MCPSetupTimeout     Duration `json:"mcp_setup_timeout"`
}

func defaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		ProvisionTimeout: Duration(30 * time.Second), StorageTimeout: Duration(10 * time.Second),
		FinalizeTimeout: Duration(30 * time.Second), CheckpointTimeout: Duration(2 * time.Minute),
		TurnTimeout: Duration(4 * time.Minute), HarnessStartTimeout: Duration(18 * time.Second),
		AGRequestTimeout: Duration(10 * time.Second), MintTimeout: Duration(25 * time.Second),
		RevokeTimeout: Duration(18 * time.Second), ToolCredentialWait: Duration(75 * time.Second),
		MCPRequestTimeout: Duration(10 * time.Second), MCPFramingTimeout: Duration(5 * time.Second),
		MCPSetupTimeout: Duration(5 * time.Second),
	}
}

func (s *RuntimeSettings) configure(lookup func(string) (string, bool)) error {
	stringValue(lookup, "THINKPIXELAR_RUNTIME_CONFIG_FILE", func(value string) { s.WorkspaceConfigFile = value })
	stringValue(lookup, "THINKPIXELAR_AGENTD_CONFIG_FILE", func(value string) { s.AgentdConfigFile = value })
	settings := []struct {
		env string
		dst *Duration
		max time.Duration
	}{
		{"THINKPIXELAR_PROVISION_TIMEOUT", &s.ProvisionTimeout, 5 * time.Minute},
		{"THINKPIXELAR_STORAGE_TIMEOUT", &s.StorageTimeout, time.Minute},
		{"THINKPIXELAR_FINALIZE_TIMEOUT", &s.FinalizeTimeout, 2 * time.Minute},
		{"THINKPIXELAR_CHECKPOINT_TIMEOUT", &s.CheckpointTimeout, 5 * time.Minute},
		{"THINKPIXELAR_TURN_TIMEOUT", &s.TurnTimeout, 10 * time.Minute},
		{"THINKPIXELAR_HARNESS_START_TIMEOUT", &s.HarnessStartTimeout, time.Minute},
		{"THINKPIXELAR_AG_REQUEST_TIMEOUT", &s.AGRequestTimeout, time.Minute},
		{"THINKPIXELAR_LLMGW_MINT_TIMEOUT", &s.MintTimeout, time.Minute},
		{"THINKPIXELAR_LLMGW_REVOKE_TIMEOUT", &s.RevokeTimeout, time.Minute},
		{"THINKPIXELAR_TOOL_CREDENTIAL_WAIT", &s.ToolCredentialWait, 5 * time.Minute},
		{"TPTG_MCP_REQUEST_TIMEOUT", &s.MCPRequestTimeout, 2 * time.Minute},
		{"TPTG_MCP_FRAMING_TIMEOUT", &s.MCPFramingTimeout, 2 * time.Minute},
		{"TPTG_MCP_SETUP_TIMEOUT", &s.MCPSetupTimeout, 2 * time.Minute},
	}
	for _, setting := range settings {
		if value, ok := lookup(setting.env); ok {
			parsed, err := time.ParseDuration(value)
			if err != nil {
				return fmt.Errorf("%s must be a Go duration", setting.env)
			}
			*setting.dst = Duration(parsed)
		}
		d := setting.dst.Duration()
		if d < time.Second || d > setting.max || d%time.Millisecond != 0 {
			return fmt.Errorf("%s must be between 1s and %s in whole milliseconds", setting.env, setting.max)
		}
	}
	return nil
}
