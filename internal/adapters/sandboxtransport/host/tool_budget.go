package agentdhost

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

type runToolBudget struct {
	url             string
	http            *http.Client
	run             primitives.ID
	deadline        time.Time
	token           []byte
	recordingDigest string
	playbackStatus  string
}

func newRunToolBudget(endpoint, ca string, run primitives.ID, deadline time.Time, token []byte) (*runToolBudget, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.EscapedPath() != "/mcp" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, ErrHost
	}
	u.Path += "/tool-budget/v1"
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if ca != "" {
		roots, err := x509.SystemCertPool()
		if err != nil || !roots.AppendCertsFromPEM([]byte(ca)) {
			return nil, ErrHost
		}
		transport.TLSClientConfig.RootCAs = roots
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return &runToolBudget{url: u.String(), http: client, run: run, deadline: deadline, token: token}, nil
}

func (b *runToolBudget) read(ctx context.Context, method string) (*uint64, error) {
	defer b.http.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, method, b.url, nil)
	if err != nil {
		return nil, ErrHost
	}
	req.Header.Set("Authorization", "Bearer "+string(b.token))
	res, err := b.http.Do(req)
	if err != nil {
		return nil, ErrHost
	}
	defer res.Body.Close()
	var out struct {
		Version         string        `json:"schema_version"`
		Run             primitives.ID `json:"run_id"`
		Limit           int           `json:"tool_calls_limit"`
		Used            *uint64       `json:"tool_calls_used"`
		Deadline        time.Time     `json:"expires_at"`
		RecordingDigest string        `json:"recording_digest"`
		PlaybackStatus  string        `json:"playback_status"`
		Closed          *bool         `json:"closed"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	if err != nil || len(raw) > 4096 || res.StatusCode != http.StatusOK {
		return nil, ErrHost
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	version := "1.0.0"
	if b.recordingDigest != "" {
		version = "2.0.0"
	}
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF ||
		out.Version != version || out.RecordingDigest != b.recordingDigest || out.Run != b.run || out.Limit != 1 ||
		out.Deadline.IsZero() || out.Deadline.After(b.deadline) || out.Closed == nil {
		return nil, ErrHost
	}
	if method == http.MethodGet && !*out.Closed && out.Used == nil && out.PlaybackStatus == "" && time.Now().Before(out.Deadline) {
		return nil, nil
	}
	if method == http.MethodPost && *out.Closed && out.Used != nil && *out.Used <= 1 {
		if b.recordingDigest == "" && out.PlaybackStatus != "" || b.recordingDigest != "" &&
			!(out.PlaybackStatus == "diverged" || out.PlaybackStatus == "unconsumed" || out.PlaybackStatus == "matched" && *out.Used == 1) {
			return nil, ErrHost
		}
		b.playbackStatus = out.PlaybackStatus
		return out.Used, nil
	}
	return nil, ErrHost
}
