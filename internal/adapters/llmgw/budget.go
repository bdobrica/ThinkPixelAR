package llmgw

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

// BudgetRoute is operator configuration for one qualified immutable LLMGW
// route. A governed Run supplies the budget independently.
type BudgetRoute struct {
	ProviderID      string               `json:"provider_id"`
	ModelID         string               `json:"model_id"`
	MaxOutputTokens int                  `json:"max_output_tokens"`
	ToolNamespace   string               `json:"tool_namespace,omitempty"`
	ToolName        string               `json:"tool_name,omitempty"`
	Fallback        *BudgetFallbackRoute `json:"fallback,omitempty"`
}

type BudgetFallbackRoute struct {
	ProviderID    string `json:"provider_id"`
	ModelID       string `json:"model_id"`
	ProviderModel string `json:"provider_model"`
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
var fallbackModelName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (b BudgetRoute) Valid() bool {
	if f := b.Fallback; f != nil &&
		(!keyID.MatchString(f.ProviderID) || !keyID.MatchString(f.ModelID) || f.ProviderID == b.ProviderID ||
			f.ModelID == b.ModelID || !fallbackModelName.MatchString(f.ProviderModel) || b.ToolName != "") {
		return false
	}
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
	if route.Fallback != nil {
		if !fallbackModelName.MatchString(k.model) || route.Fallback.ProviderModel == k.model {
			return Key{}, ErrKeys
		}
		version = "1.2.0"
	} else if route.ToolName != "" {
		version = "1.1.0"
	}
	policy := budgetPolicy{SchemaVersion: version, BudgetRoute: route, DisableTools: route.ToolName == "", ProviderModel: k.model, LimitNanoUSD: micros * 1000}
	return k.mint(ctx, tenant, execution, deadline, &policy)
}

type BudgetReceipt struct {
	MeasuredNanoUSD uint64
	Fallback        *runtimeevent.ModelFallbackReceipt
}

// RetireBudgeted cuts off new reservations and reads the confirmed measured
// cost. The key remains disabled so accounting survives completion.
func (k *Keys) RetireBudgeted(ctx context.Context, key Key) (BudgetReceipt, error) {
	if !keyID.MatchString(key.ID) || key.budget == nil {
		return BudgetReceipt{}, ErrKeys
	}
	ctx, cancel := context.WithTimeout(ctx, k.revokeTimeout)
	defer cancel()
	path := "/admin/keys/" + key.ID
	response, err := k.call(ctx, http.MethodPut, path, []byte(`{"enabled":false}`))
	if err != nil {
		return BudgetReceipt{}, err
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return BudgetReceipt{}, ErrKeys
	}
	response, err = k.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return BudgetReceipt{}, err
	}
	defer response.Body.Close()
	var receipt struct {
		ID                string        `json:"id"`
		Enabled           *bool         `json:"enabled"`
		Budget            *budgetPolicy `json:"responses_budget"`
		ReservedNanoUSD   *uint64       `json:"responses_reserved_nano_usd"`
		MeasuredFallbacks *uint64       `json:"responses_measured_fallbacks"`
		Usage             *struct {
			Total      *uint64 `json:"total_requests"`
			Unmeasured *uint64 `json:"unmeasured_requests"`
			Measured   *uint64 `json:"measured_nano_usd"`
		} `json:"responses_budget_usage"`
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8193))
	if err != nil || len(raw) > 8192 || response.StatusCode != http.StatusOK || json.Unmarshal(raw, &receipt) != nil ||
		receipt.ID != key.ID || receipt.Enabled == nil || *receipt.Enabled ||
		!reflect.DeepEqual(receipt.Budget, key.budget) ||
		receipt.ReservedNanoUSD == nil || *receipt.ReservedNanoUSD > key.budget.LimitNanoUSD ||
		receipt.Usage == nil || receipt.Usage.Total == nil || receipt.Usage.Unmeasured == nil ||
		*receipt.Usage.Unmeasured != 0 || receipt.Usage.Measured == nil || *receipt.Usage.Measured > *receipt.ReservedNanoUSD {
		return BudgetReceipt{}, ErrKeys
	}
	result := BudgetReceipt{MeasuredNanoUSD: *receipt.Usage.Measured}
	if fallback := key.budget.Fallback; fallback != nil {
		if receipt.MeasuredFallbacks == nil || *receipt.MeasuredFallbacks > *receipt.Usage.Total {
			return BudgetReceipt{}, ErrKeys
		}
		result.Fallback = &runtimeevent.ModelFallbackReceipt{
			SchemaVersion: "1.0.0", FromRoute: key.budget.ProviderModel, ToRoute: fallback.ProviderModel,
			Reason: "provider_unavailable", Count: *receipt.MeasuredFallbacks,
		}
	}
	return result, nil
}
