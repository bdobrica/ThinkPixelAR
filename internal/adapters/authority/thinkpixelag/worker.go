package thinkpixelag

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type Worker struct {
	base     string
	workerID primitives.ID
	client   *http.Client
}

type Lease struct {
	RunID        primitives.ID `json:"run_id"`
	State        string        `json:"state"`
	StateVersion uint64        `json:"state_version"`
	WorkerID     primitives.ID `json:"worker_id"`
	LeaseID      primitives.ID `json:"lease_id"`
	Fence        uint64        `json:"fencing_token"`
	ExpiresAt    time.Time     `json:"expires_at,omitempty"`
}

type Claim struct {
	Lease
	AgentID       primitives.ID `json:"agent_id"`
	VersionDigest string        `json:"version_digest"`
	Deadline      time.Time     `json:"deadline_at"`
	Envelope      Envelope      `json:"resource_envelope"`
}

type Resource struct {
	Name    string `json:"name"`
	Unit    string `json:"unit"`
	Granted string `json:"granted"`
}

type Envelope struct {
	ID             primitives.ID   `json:"envelope_id"`
	Version        uint64          `json:"envelope_version"`
	Resources      []Resource      `json:"resources"`
	Constraints    json.RawMessage `json:"resolved_constraints"`
	ImageDigest    string          `json:"image_digest"`
	ApprovalID     primitives.ID   `json:"approval_id"`
	PolicyDigest   string          `json:"policy_digest"`
	PolicyVersion  uint64          `json:"policy_version"`
	PolicyDecision primitives.ID   `json:"policy_decision_id"`
}

var (
	sha256Digest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	replayKey    = regexp.MustCompile(`^[A-Za-z0-9._~-]{16,128}$`)
)

// NewWorker uses a dedicated trust root and mutual TLS. A distinct TLS server
// name is accepted for an explicit loopback port-forward.
func NewWorker(endpoint, serverName string, workerID primitives.ID, ca []byte, certificate tls.Certificate) (*Worker, error) {
	return NewWorkerWithTimeout(endpoint, serverName, workerID, ca, certificate, 10*time.Second)
}

func NewWorkerWithTimeout(endpoint, serverName string, workerID primitives.ID, ca []byte, certificate tls.Certificate, timeout time.Duration) (*Worker, error) {
	u, err := url.Parse(endpoint)
	if timeout < time.Second || timeout > time.Minute || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" ||
		serverName == "" || serverName != u.Hostname() && !net.ParseIP(u.Hostname()).IsLoopback() || len(certificate.Certificate) == 0 || certificate.PrivateKey == nil || !validID(workerID) {
		return nil, authority.ErrUnavailable
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, authority.ErrUnavailable
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: serverName, Certificates: []tls.Certificate{certificate}}
	return &Worker{endpoint, workerID, &http.Client{Transport: transport, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (w *Worker) Claim(ctx context.Context, run primitives.ID, key string) (Claim, error) {
	var result Claim
	if err := w.post(ctx, run, "claim", key, []byte("{}"), &result); err != nil {
		return Claim{}, err
	}
	e := result.Envelope
	if !w.validLease(result.Lease, run) || result.State != "ADMITTED" || !result.ExpiresAt.After(time.Now()) || result.ExpiresAt.After(result.Deadline) ||
		!validID(result.AgentID) || !sha256Digest.MatchString(result.VersionDigest) || !sha256Digest.MatchString(e.ImageDigest) || !sha256Digest.MatchString(e.PolicyDigest) ||
		!validID(e.ID) || !validID(e.ApprovalID) || !validID(e.PolicyDecision) || e.Version == 0 || e.PolicyVersion == 0 || len(e.Constraints) < 2 || e.Constraints[0] != '{' {
		return Claim{}, authority.ErrDenied
	}
	return result, nil
}

func (w *Worker) Heartbeat(ctx context.Context, lease Lease, key string) (Lease, error) {
	return w.mutate(ctx, lease, "heartbeat", lease.State, key)
}

func (w *Worker) Start(ctx context.Context, lease Lease, key string) (Lease, error) {
	return w.mutate(ctx, lease, "start", "RUNNING", key)
}

func (w *Worker) Finish(ctx context.Context, lease Lease, success bool, key string) (Lease, error) {
	if success {
		return w.mutate(ctx, lease, "complete", "COMPLETED", key)
	}
	return w.mutate(ctx, lease, "fail", "FAILED", key)
}

func (w *Worker) mutate(ctx context.Context, lease Lease, action, state, key string) (Lease, error) {
	if !w.validLease(lease, lease.RunID) || lease.State != "ADMITTED" && lease.State != "RUNNING" {
		return Lease{}, authority.ErrDenied
	}
	body, _ := json.Marshal(struct {
		ID    primitives.ID `json:"lease_id"`
		Fence uint64        `json:"fencing_token"`
	}{lease.LeaseID, lease.Fence})
	var result Lease
	if err := w.post(ctx, lease.RunID, action, key, body, &result); err != nil {
		return Lease{}, err
	}
	if !w.validLease(result, lease.RunID) || result.LeaseID != lease.LeaseID || result.Fence != lease.Fence || result.State != state || result.StateVersion < lease.StateVersion {
		return Lease{}, authority.ErrDenied
	}
	if state == "ADMITTED" || state == "RUNNING" {
		if !result.ExpiresAt.After(time.Now()) || result.ExpiresAt.Truncate(time.Microsecond).Before(lease.ExpiresAt.Truncate(time.Microsecond)) {
			return Lease{}, authority.ErrDenied
		}
	} else if !result.ExpiresAt.IsZero() {
		return Lease{}, authority.ErrDenied
	}
	return result, nil
}

func validID(id primitives.ID) bool {
	_, err := primitives.ParseID(string(id))
	return err == nil
}

func (w *Worker) validLease(lease Lease, run primitives.ID) bool {
	return validID(run) && lease.RunID == run && lease.WorkerID == w.workerID && validID(lease.LeaseID) && lease.Fence != 0 && lease.StateVersion != 0
}

func (w *Worker) post(ctx context.Context, run primitives.ID, action, key string, body []byte, result any) error {
	if !validID(run) || !replayKey.MatchString(key) {
		return authority.ErrDenied
	}
	// A committed mutation may lose its response. Reuse its proof and key
	// while the caller's confirmed lease still permits a retry.
	for range 3 {
		err := w.postOnce(ctx, run, action, key, body, result)
		if err != authority.ErrUnavailable || ctx.Err() != nil {
			return err
		}
	}
	return authority.ErrUnavailable
}

func (w *Worker) postOnce(ctx context.Context, run primitives.ID, action, key string, body []byte, result any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, w.base+"/v1/trusted/runs/"+string(run)+"/worker/"+action, bytes.NewReader(body))
	if err != nil {
		return authority.ErrUnavailable
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", key)
	response, err := w.client.Do(request)
	if err != nil {
		return authority.ErrUnavailable
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest:
		return authority.ErrDenied
	case http.StatusConflict:
		return authority.ErrConflict
	case http.StatusOK:
	default:
		return authority.ErrUnavailable
	}
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(raw) > limit {
		return authority.ErrUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(result) != nil || decoder.Decode(new(any)) != io.EOF {
		return authority.ErrUnavailable
	}
	return nil
}
