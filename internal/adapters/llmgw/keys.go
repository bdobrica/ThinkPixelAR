// Package llmgw provisions model-only, short-lived keys through the gateway's
// existing admin API. The admin credential never becomes an Execution input.
package llmgw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

var ErrKeys = errors.New("LLMGW Execution key operation failed")

var keyID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var modelID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)
var credential = regexp.MustCompile(`^[a-zA-Z0-9_.-]{16,512}$`)

type Keys struct {
	base, model, token         string
	client                     *http.Client
	mintTimeout, revokeTimeout time.Duration
	rateLimit                  int
}

type Key struct {
	ID     string
	Secret []byte
	budget *budgetPolicy
}

func (*Keys) String() string     { return "[LLMGW key issuer]" }
func (k *Keys) GoString() string { return k.String() }
func (Key) String() string       { return "[LLMGW Execution key]" }
func (k Key) GoString() string   { return k.String() }

// NewKeys requires HTTPS or an explicit loopback tunnel for the trusted admin
// connection. Redirects and ambient proxy configuration are disabled.
func NewKeys(base, model, token string) (*Keys, error) {
	return NewKeysWithConfig(base, model, token, 25*time.Second, 10*time.Second, 12)
}

func NewKeysWithTimeouts(base, model, token string, mintTimeout, revokeTimeout time.Duration) (*Keys, error) {
	return NewKeysWithConfig(base, model, token, mintTimeout, revokeTimeout, 12)
}

func NewKeysWithConfig(base, model, token string, mintTimeout, revokeTimeout time.Duration, rateLimitPerMinute int) (*Keys, error) {
	u, err := url.Parse(base)
	if mintTimeout < time.Second || mintTimeout > time.Minute || revokeTimeout < time.Second || revokeTimeout > time.Minute ||
		rateLimitPerMinute < 1 || rateLimitPerMinute > 600 ||
		err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(base, "#") ||
		!(u.Scheme == "https" || u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) ||
		!modelID.MatchString(model) || !credential.MatchString(token) && !validAdminToken(token) {
		return nil, ErrKeys
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	// Allow time for the gateway to acknowledge a durable key creation.
	// Mint is still single-attempt, and the caller can shorten this budget.
	return &Keys{base, model, token, &http.Client{Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, mintTimeout, revokeTimeout, rateLimitPerMinute}, nil
}

func validAdminToken(token string) bool {
	if len(token) < 16 || len(token) > 4096 {
		return false
	}
	for _, c := range token {
		if c < '!' || c > '~' {
			return false
		}
	}
	return true
}

// Mint has no automatic retry. An ambiguous create can leave an unused key
// until its cutoff. The name and tags allow the operator to identify that key.
func (k *Keys) Mint(ctx context.Context, tenant, execution primitives.ID, deadline time.Time) (Key, error) {
	return k.mint(ctx, tenant, execution, deadline, nil)
}

func (k *Keys) mint(ctx context.Context, tenant, execution primitives.ID, deadline time.Time, budget *budgetPolicy) (Key, error) {
	now := time.Now().UTC()
	deadline = deadline.UTC().Truncate(time.Second)
	if _, err := primitives.ParseID(string(tenant)); err != nil {
		return Key{}, ErrKeys
	}
	if _, err := primitives.ParseID(string(execution)); err != nil || !deadline.After(now) || deadline.After(now.Add(10*time.Minute)) {
		return Key{}, ErrKeys
	}
	body, _ := json.Marshal(struct {
		Name    string            `json:"name"`
		Models  []string          `json:"allowed_models"`
		Rate    int               `json:"rate_limit_per_minute"`
		Expires time.Time         `json:"expires_at"`
		Tags    map[string]string `json:"tags"`
		Budget  *budgetPolicy     `json:"responses_budget,omitempty"`
	}{"thinkpixelar-" + string(execution), []string{k.model}, k.rateLimit, deadline, map[string]string{"tenant_id": string(tenant), "execution_id": string(execution)}, budget})
	ctx, cancel := context.WithTimeout(ctx, k.mintTimeout)
	defer cancel()
	res, err := k.call(ctx, http.MethodPost, "/admin/keys", body)
	if err != nil {
		return Key{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		return Key{}, ErrKeys
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8193))
	defer clear(raw)
	var created struct {
		ID, Key       string
		AllowedModels []string  `json:"allowed_models"`
		ExpiresAt     time.Time `json:"expires_at"`
		Enabled       bool
		Budget        *budgetPolicy `json:"responses_budget"`
	}
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &created) != nil || !keyID.MatchString(created.ID) {
		return Key{}, ErrKeys
	}
	if !credential.MatchString(created.Key) || !created.Enabled || len(created.AllowedModels) != 1 || created.AllowedModels[0] != k.model || !created.ExpiresAt.Equal(deadline) {
		// If the gateway returned an identifiable but unexpected key, preserve
		// that identity so the caller can still retire it.
		return Key{ID: created.ID}, ErrKeys
	}
	if budget != nil && (!reflect.DeepEqual(created.Budget, budget) || !strings.HasPrefix(created.Key, "sk-budget-")) {
		return Key{ID: created.ID}, ErrKeys
	}
	return Key{ID: created.ID, Secret: []byte(created.Key), budget: budget}, nil
}

func (k *Keys) Revoke(ctx context.Context, id string) error {
	if !keyID.MatchString(id) {
		return ErrKeys
	}
	ctx, cancel := context.WithTimeout(ctx, k.revokeTimeout)
	defer cancel()
	res, err := k.call(ctx, http.MethodDelete, "/admin/keys/"+id, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return nil
	default:
		return ErrKeys
	}
}

func (k *Keys) call(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, k.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, ErrKeys
	}
	req.Header.Set("Authorization", "Bearer "+k.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := k.client.Do(req)
	if err != nil {
		return nil, ErrKeys
	}
	return res, nil
}
