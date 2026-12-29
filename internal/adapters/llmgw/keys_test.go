package llmgw

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type keyRoundTrip func(*http.Request) (*http.Response, error)

func (f keyRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMintWaitsForAcknowledgementWithoutRetry(t *testing.T) {
	for _, callerBound := range []bool{false, true} {
		name := "accepts slow reply"
		if callerBound {
			name = "caller deadline still bounds mint"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				keys, err := NewKeys("http://127.0.0.1:8080", "gpt-6-luna", "fixture-operator-token")
				if err != nil {
					t.Fatal(err)
				}
				now := time.Now()
				id, err := primitives.NewID(now)
				if err != nil {
					t.Fatal(err)
				}
				expires := now.Add(time.Minute).UTC().Truncate(time.Second)
				calls := 0
				keys.client.Transport = keyRoundTrip(func(r *http.Request) (*http.Response, error) {
					calls++
					timer := time.NewTimer(11 * time.Second)
					defer timer.Stop()
					select {
					case <-r.Context().Done():
						return nil, r.Context().Err()
					case <-timer.C:
					}
					raw, _ := json.Marshal(map[string]any{
						"id": string(id), "key": "fixture-execution-key", "enabled": true,
						"allowed_models": []string{"gpt-6-luna"}, "expires_at": expires,
					})
					return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
				})
				ctx := t.Context()
				if callerBound {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
				}
				key, err := keys.Mint(ctx, id, id, expires)
				if calls != 1 {
					t.Fatalf("mint sent %d requests", calls)
				}
				if callerBound {
					if !errors.Is(err, ErrKeys) || key.ID != "" {
						t.Fatalf("mint passed its caller deadline: %v", err)
					}
				} else if err != nil || key.ID != string(id) {
					t.Fatalf("slow acknowledgement failed: %v", err)
				}
			})
		})
	}
}

func TestLiveExecutionKey(t *testing.T) {
	base := os.Getenv("THINKPIXELAR_TEST_LLMGW_ADMIN_URL")
	if base == "" {
		t.Skip("set the operator-authorized LLMGW admin URL and token file")
	}
	raw, err := os.ReadFile(os.Getenv("THINKPIXELAR_TEST_LLMGW_ADMIN_TOKEN_FILE"))
	if err != nil {
		t.Fatal("cannot read the gateway admin token file")
	}
	defer clear(raw)
	client, err := NewKeys(base, "gpt-6-luna", strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tenant, err := primitives.NewID(now)
	if err != nil {
		t.Fatal(err)
	}
	execution, err := primitives.NewID(now)
	if err != nil {
		t.Fatal(err)
	}
	key, err := client.Mint(t.Context(), tenant, execution, now.Add(2*time.Minute))
	t.Cleanup(func() {
		clear(key.Secret)
		if key.ID != "" {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if e := client.Revoke(ctx, key.ID); e != nil {
				t.Error("could not retire the scoped live test key")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(want int) error {
		// Invalid JSON authenticates through the real Responses entrypoint
		// without starting inference or recording any provider usage.
		req, e := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/v1/responses", strings.NewReader("{"))
		if e != nil {
			return e
		}
		req.Header.Set("Authorization", "Bearer "+string(key.Secret))
		req.Header.Set("Content-Type", "application/json")
		res, e := client.client.Do(req)
		if e != nil {
			return errors.New("live key validation request failed")
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("gateway returned HTTP %d, want %d", res.StatusCode, want)
		}
		return nil
	}
	if err = check(http.StatusBadRequest); err != nil {
		t.Fatal(err)
	}
	if err = client.Revoke(t.Context(), key.ID); err != nil {
		t.Fatal(err)
	}
	if err = check(http.StatusUnauthorized); err != nil {
		t.Fatal(err)
	}
	t.Logf("gateway key %s authenticated the Responses endpoint and was then rejected after retirement", key.ID)
}

func TestBudgetedMintRequiresExactAcknowledgedPolicy(t *testing.T) {
	id, err := primitives.NewID(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	k, err := NewKeys("http://127.0.0.1:8080", "pinned-model", "temporary-caller-key")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	route := BudgetRoute{ProviderID: string(id), ModelID: string(id), MaxOutputTokens: 32}
	for _, legacy := range []bool{true, false} {
		k.client.Transport = keyRoundTrip(func(r *http.Request) (*http.Response, error) {
			var body struct {
				Budget *budgetPolicy `json:"responses_budget"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Budget == nil ||
				!body.Budget.DisableTools || body.Budget.LimitNanoUSD != 25000 {
				t.Fatal("gateway received an unbounded policy")
			}
			value := map[string]any{
				"id": string(id), "key": "sk-budget-synthetic-key-value", "enabled": true,
				"allowed_models": []string{"pinned-model"}, "expires_at": deadline,
			}
			if !legacy {
				value["responses_budget"] = body.Budget
			}
			raw, _ := json.Marshal(value)
			return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
		})
		key, err := k.MintBudgeted(t.Context(), id, id, deadline, route, 25)
		if legacy {
			if err == nil || key.ID != string(id) || len(key.Secret) != 0 {
				t.Fatal("unacknowledged limit left a usable model key")
			}
		} else if err != nil || len(key.Secret) == 0 {
			t.Fatal("acknowledged limit was rejected")
		}
		clear(key.Secret)
	}
}
