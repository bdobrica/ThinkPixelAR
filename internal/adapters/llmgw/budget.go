package llmgw

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"regexp"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

// BudgetRoute is operator configuration for one qualified immutable LLMGW
// route. A governed Run supplies the budget independently.
type BudgetRoute struct {
	ProviderID      string `json:"provider_id"`
	ModelID         string `json:"model_id"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	ToolNamespace   string `json:"tool_namespace,omitempty"`
	ToolName        string `json:"tool_name,omitempty"`
}

type budgetPolicy struct {
	SchemaVersion string `json:"schema_version"`
	BudgetRoute
	DisableTools  bool   `json:"disable_tools,omitempty"`
	ProviderModel string `json:"provider_model"`
	LimitNanoUSD  uint64 `json:"limit_nano_usd"`
}

const maxBudgetNanoUSD uint64 = 9_007_199_254_740_991

var budgetToolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func (b BudgetRoute) Valid() bool {
	return keyID.MatchString(b.ProviderID) && keyID.MatchString(b.ModelID) && b.MaxOutputTokens > 0 && b.MaxOutputTokens <= math.MaxInt32 &&
		(b.ToolName == "" && b.ToolNamespace == "" ||
			budgetToolName.MatchString(b.ToolName) && (b.ToolNamespace == "" || budgetToolName.MatchString(b.ToolNamespace)))
}

// SupportsBudgetMicros checks that the grant fits the gateway wire contract.
func SupportsBudgetMicros(micros uint64) bool {
	return micros <= maxBudgetNanoUSD/1000
}

func (k *Keys) MintBudgeted(ctx context.Context, tenant, execution primitives.ID, deadline time.Time, route BudgetRoute, micros uint64) (Key, error) {
	if !route.Valid() || !SupportsBudgetMicros(micros) {
		return Key{}, ErrKeys
	}
	version := "1.0.0"
	if route.ToolName != "" {
		version = "1.1.0"
	}
	policy := budgetPolicy{SchemaVersion: version, BudgetRoute: route, DisableTools: route.ToolName == "", ProviderModel: k.model, LimitNanoUSD: micros * 1000}
	return k.mint(ctx, tenant, execution, deadline, &policy)
}

// RetireBudgeted cuts off new reservations and reads the confirmed measured
// cost. The key remains disabled so accounting survives completion.
func (k *Keys) RetireBudgeted(ctx context.Context, key Key) (uint64, error) {
	if !keyID.MatchString(key.ID) || key.budget == nil {
		return 0, ErrKeys
	}
	ctx, cancel := context.WithTimeout(ctx, k.revokeTimeout)
	defer cancel()
	path := "/admin/keys/" + key.ID
	response, err := k.call(ctx, http.MethodPut, path, []byte(`{"enabled":false}`))
	if err != nil {
		return 0, err
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, ErrKeys
	}
	response, err = k.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	var receipt struct {
		ID              string        `json:"id"`
		Enabled         *bool         `json:"enabled"`
		Budget          *budgetPolicy `json:"responses_budget"`
		ReservedNanoUSD *uint64       `json:"responses_reserved_nano_usd"`
		Usage           *struct {
			Total      *uint64 `json:"total_requests"`
			Unmeasured *uint64 `json:"unmeasured_requests"`
			Measured   *uint64 `json:"measured_nano_usd"`
		} `json:"responses_budget_usage"`
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8193))
	if err != nil || len(raw) > 8192 || response.StatusCode != http.StatusOK || json.Unmarshal(raw, &receipt) != nil ||
		receipt.ID != key.ID || receipt.Enabled == nil || *receipt.Enabled ||
		receipt.Budget == nil || *receipt.Budget != *key.budget ||
		receipt.ReservedNanoUSD == nil || *receipt.ReservedNanoUSD > key.budget.LimitNanoUSD ||
		receipt.Usage == nil || receipt.Usage.Total == nil || receipt.Usage.Unmeasured == nil ||
		*receipt.Usage.Unmeasured != 0 || receipt.Usage.Measured == nil || *receipt.Usage.Measured > *receipt.ReservedNanoUSD {
		return 0, ErrKeys
	}
	return *receipt.Usage.Measured, nil
}
