package config

import (
	"fmt"
	"strconv"
	"time"
)

// RuntimeSettings holds operator budgets. These can shorten or bound work
// within a grant, but never extend its deadline or the current lease.
type RuntimeSettings struct {
	WorkspaceConfigFile     string   `json:"workspace_config_file,omitempty"`
	AgentdConfigFile        string   `json:"agentd_config_file,omitempty"`
	ProvisionTimeout        Duration `json:"provision_timeout"`
	StorageTimeout          Duration `json:"storage_timeout"`
	FinalizeTimeout         Duration `json:"finalize_timeout"`
	CheckpointTimeout       Duration `json:"checkpoint_timeout"`
	TurnTimeout             Duration `json:"turn_timeout"`
	HarnessStartTimeout     Duration `json:"harness_start_timeout"`
	HarnessStopGrace        Duration `json:"harness_stop_grace"`
	HarnessKillWait         Duration `json:"harness_kill_wait"`
	AGRequestTimeout        Duration `json:"ag_request_timeout"`
	AGHeartbeatInterval     Duration `json:"ag_heartbeat_interval"`
	WorkPollInterval        Duration `json:"work_poll_interval"`
	LocalGrantDuration      Duration `json:"local_grant_duration"`
	LocalMaxGrantDuration   Duration `json:"local_max_grant_duration"`
	MintTimeout             Duration `json:"mint_timeout"`
	RevokeTimeout           Duration `json:"revoke_timeout"`
	LLMGWRateLimitPerMinute int      `json:"llmgw_rate_limit_per_minute"`
	ToolCredentialWait      Duration `json:"tool_credential_wait"`
	MCPRequestTimeout       Duration `json:"mcp_request_timeout"`
	MCPFramingTimeout       Duration `json:"mcp_framing_timeout"`
	MCPSetupTimeout         Duration `json:"mcp_setup_timeout"`
	CleanupInterval         Duration `json:"cleanup_interval"`
	CleanupBudget           Duration `json:"cleanup_budget"`
	CleanupBatchSize        int      `json:"cleanup_batch_size"`
	AgentdMaxConnections    int      `json:"agentd_max_connections"`
}

func defaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		ProvisionTimeout:        Duration(30 * time.Second),
		StorageTimeout:          Duration(10 * time.Second),
		FinalizeTimeout:         Duration(30 * time.Second),
		CheckpointTimeout:       Duration(2 * time.Minute),
		TurnTimeout:             Duration(4 * time.Minute),
		HarnessStartTimeout:     Duration(18 * time.Second),
		HarnessStopGrace:        Duration(time.Second),
		HarnessKillWait:         Duration(time.Second),
		AGRequestTimeout:        Duration(10 * time.Second),
		AGHeartbeatInterval:     Duration(10 * time.Second),
		WorkPollInterval:        Duration(time.Second),
		LocalGrantDuration:      Duration(10 * time.Minute),
		LocalMaxGrantDuration:   Duration(10 * time.Minute),
		MintTimeout:             Duration(25 * time.Second),
		RevokeTimeout:           Duration(18 * time.Second),
		LLMGWRateLimitPerMinute: 12,
		ToolCredentialWait:      Duration(75 * time.Second),
		MCPRequestTimeout:       Duration(10 * time.Second),
		MCPFramingTimeout:       Duration(5 * time.Second),
		MCPSetupTimeout:         Duration(5 * time.Second),
		CleanupInterval:         Duration(5 * time.Second),
		CleanupBudget:           Duration(5 * time.Second),
		CleanupBatchSize:        32,
		AgentdMaxConnections:    8,
	}
}

func (s *RuntimeSettings) configure(lookup func(string) (string, bool)) error {
	stringValue(lookup, "THINKPIXELAR_RUNTIME_CONFIG_FILE", func(value string) { s.WorkspaceConfigFile = value })
	stringValue(lookup, "THINKPIXELAR_AGENTD_CONFIG_FILE", func(value string) { s.AgentdConfigFile = value })
	settings := []struct {
		env      string
		dst      *Duration
		min, max time.Duration
	}{
		{"THINKPIXELAR_PROVISION_TIMEOUT", &s.ProvisionTimeout, time.Second, 5 * time.Minute},
		{"THINKPIXELAR_STORAGE_TIMEOUT", &s.StorageTimeout, time.Second, time.Minute},
		{"THINKPIXELAR_FINALIZE_TIMEOUT", &s.FinalizeTimeout, time.Second, 2 * time.Minute},
		{"THINKPIXELAR_CHECKPOINT_TIMEOUT", &s.CheckpointTimeout, time.Second, 5 * time.Minute},
		{"THINKPIXELAR_TURN_TIMEOUT", &s.TurnTimeout, time.Second, 10 * time.Minute},
		{"THINKPIXELAR_HARNESS_START_TIMEOUT", &s.HarnessStartTimeout, time.Second, time.Minute},
		{"THINKPIXELAR_HARNESS_STOP_GRACE", &s.HarnessStopGrace, 100 * time.Millisecond, 4 * time.Second},
		{"THINKPIXELAR_HARNESS_KILL_WAIT", &s.HarnessKillWait, 100 * time.Millisecond, 4 * time.Second},
		{"THINKPIXELAR_AG_REQUEST_TIMEOUT", &s.AGRequestTimeout, time.Second, time.Minute},
		{"THINKPIXELAR_AG_HEARTBEAT_INTERVAL", &s.AGHeartbeatInterval, time.Second, time.Minute},
		{"THINKPIXELAR_WORK_POLL_INTERVAL", &s.WorkPollInterval, 250 * time.Millisecond, 30 * time.Second},
		{"THINKPIXELAR_LOCAL_GRANT_DURATION", &s.LocalGrantDuration, 10 * time.Second, time.Hour},
		{"THINKPIXELAR_LOCAL_MAX_GRANT_DURATION", &s.LocalMaxGrantDuration, 10 * time.Second, 24 * time.Hour},
		{"THINKPIXELAR_LLMGW_MINT_TIMEOUT", &s.MintTimeout, time.Second, time.Minute},
		{"THINKPIXELAR_LLMGW_REVOKE_TIMEOUT", &s.RevokeTimeout, time.Second, time.Minute},
		{"THINKPIXELAR_TOOL_CREDENTIAL_WAIT", &s.ToolCredentialWait, time.Second, 5 * time.Minute},
		{"TPTG_MCP_REQUEST_TIMEOUT", &s.MCPRequestTimeout, time.Second, 2 * time.Minute},
		{"TPTG_MCP_FRAMING_TIMEOUT", &s.MCPFramingTimeout, time.Second, 2 * time.Minute},
		{"TPTG_MCP_SETUP_TIMEOUT", &s.MCPSetupTimeout, time.Second, 2 * time.Minute},
		{"THINKPIXELAR_CLEANUP_INTERVAL", &s.CleanupInterval, 5 * time.Second, time.Minute},
		{"THINKPIXELAR_CLEANUP_BUDGET", &s.CleanupBudget, time.Second, 30 * time.Second},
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
		if d < setting.min || d > setting.max || d%time.Millisecond != 0 {
			return fmt.Errorf("%s must be between %s and %s in whole milliseconds", setting.env, setting.min, setting.max)
		}
	}
	if s.HarnessStopGrace.Duration()+s.HarnessKillWait.Duration() >= 5*time.Second {
		return fmt.Errorf("THINKPIXELAR_HARNESS_STOP_GRACE + THINKPIXELAR_HARNESS_KILL_WAIT must be less than 5s")
	}
	if s.LocalMaxGrantDuration.Duration() < s.LocalGrantDuration.Duration() {
		return fmt.Errorf("THINKPIXELAR_LOCAL_MAX_GRANT_DURATION must be at least THINKPIXELAR_LOCAL_GRANT_DURATION")
	}

	ints := []struct {
		env      string
		dst      *int
		min, max int
	}{
		{"THINKPIXELAR_LLMGW_RATE_LIMIT_PER_MINUTE", &s.LLMGWRateLimitPerMinute, 1, 600},
		{"THINKPIXELAR_CLEANUP_BATCH_SIZE", &s.CleanupBatchSize, 1, 128},
		{"THINKPIXELAR_AGENTD_MAX_CONNECTIONS", &s.AgentdMaxConnections, 1, 256},
	}
	for _, item := range ints {
		if value, ok := lookup(item.env); ok {
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("%s must be an integer", item.env)
			}
			*item.dst = parsed
		}
		if *item.dst < item.min || *item.dst > item.max {
			return fmt.Errorf("%s must be between %d and %d", item.env, item.min, item.max)
		}
	}
	return nil
}
