package llmgw

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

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
