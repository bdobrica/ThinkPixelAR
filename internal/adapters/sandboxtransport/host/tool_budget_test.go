package agentdhost

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunToolBudgetRequiresScopedGatewayReceipt(t *testing.T) {
	const run = "01941460-0000-7000-8000-000000000003"
	const token = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	deadline := time.Now().Add(time.Minute).UTC()
	var wrongRun atomic.Bool
	tg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp/tool-budget/v1" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		receipt := map[string]any{"schema_version": "1.0.0", "run_id": run, "tool_calls_limit": 1,
			"expires_at": deadline, "closed": false}
		if r.Method == http.MethodPost {
			receipt["closed"], receipt["tool_calls_used"] = true, 1
		}
		if wrongRun.Load() {
			receipt["run_id"] = "01941460-0000-7000-8000-000000000008"
		}
		_ = json.NewEncoder(w).Encode(receipt)
	}))
	defer tg.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tg.Certificate().Raw})
	budget, err := newRunToolBudget(tg.URL+"/mcp", string(ca), run, deadline, []byte(token))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := budget.read(t.Context(), http.MethodGet); err != nil {
		t.Fatal("qualified Run budget was rejected:", err)
	}
	wrongRun.Store(true)
	if _, err := budget.read(t.Context(), http.MethodGet); err == nil {
		t.Fatal("another Run's budget confirmed admission")
	}
	if _, err := budget.read(t.Context(), http.MethodPost); err == nil {
		t.Fatal("another Run's usage confirmed retirement")
	}
	wrongRun.Store(false)
	if used, err := budget.read(t.Context(), http.MethodPost); err != nil || used == nil || *used != 1 {
		t.Fatal("closed Run receipt did not confirm one acquired slot:", err)
	}
}
