package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"

	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

var (
	toolEvidenceID     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	toolEvidencePolicy = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,127}@[1-9][0-9]{0,15}$`)
)

func validToolDiagnosticsControl(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return false
	}
	host, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && host.IsLoopback()
}

func readToolDiagnostics(ctx context.Context, client *http.Client, endpoint, token string, run primitives.ID, calls uint64) (*runtimeevent.ToolDiagnosticsReceipt, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/v1/trusted/run-bindings/"+string(run)+"/tool-diagnostics", nil)
	if err != nil {
		return nil, errRuntimeConfig
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errRuntimeConfig
	}
	defer resp.Body.Close()
	const maxBody = 4096
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(raw) > maxBody || resp.StatusCode != http.StatusOK {
		return nil, errRuntimeConfig
	}
	var out runtimeevent.ToolDiagnosticsReceipt
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF ||
		out.Version != "1.0.0" || out.RunID != run || calls > 1 || (out.Tool != nil) != (calls == 1) {
		return nil, errRuntimeConfig
	}
	if t := out.Tool; t != nil {
		if !toolEvidenceID.MatchString(t.ID) || !toolEvidenceID.MatchString(t.Version) ||
			(t.Outcome != "completed" && t.Outcome != "denied" && t.Outcome != "failed") {
			return nil, errRuntimeConfig
		}
		if g := t.Guardrail; g != nil {
			if !toolEvidenceID.MatchString(g.EvaluationID) || !toolEvidencePolicy.MatchString(g.Policy) || g.Stage != "pre_tool" ||
				!(g.Decision == "allow" && t.Outcome != "denied" || g.Decision == "block" && t.Outcome == "denied") {
				return nil, errRuntimeConfig
			}
		} else if t.Outcome == "completed" {
			return nil, errRuntimeConfig
		}
	}
	return &out, nil
}
