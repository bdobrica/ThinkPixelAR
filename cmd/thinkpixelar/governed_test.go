package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/authority/thinkpixelag"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/authority"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

func TestScopedToolCredentialHandoff(t *testing.T) {
	run, _ := primitives.NewID(time.Now())
	attempt, _ := primitives.NewID(time.Now())
	tenant, _ := primitives.NewID(time.Now())
	deadline := time.Now().Add(time.Minute).UTC()
	for _, invalid := range []bool{false, true} {
		root := t.TempDir()
		r := &governedAuthorityRun{
			owner: &governedAuthority{config: governedAuthorityConfig{ToolCredentialDirectory: root}, tenant: tenant},
			grant: authority.Grant{ExpiresAt: deadline},
			claim: thinkpixelag.Claim{Lease: thinkpixelag.Lease{RunID: run}, Envelope: thinkpixelag.Envelope{PolicyVersion: 7}},
			bound: &postgres.ExecutionMaterialization{Scope: sandbox.Scope{AttemptID: attempt}},
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		type result struct {
			bearer []byte
			retire func() error
			err    error
		}
		done := make(chan result, 1)
		go func() {
			b, retire, err := r.toolCredential(ctx)
			done <- result{b, retire, err}
		}()
		path := filepath.Join(root, string(attempt))
		requestPath := filepath.Join(path, "request.json")
		var data []byte
		for ctx.Err() == nil {
			data, _ = os.ReadFile(requestPath)
			if data != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		var request struct {
			RunID         primitives.ID `json:"run_id"`
			AttemptID     primitives.ID `json:"attempt_id"`
			TenantID      primitives.ID `json:"tenant_id"`
			PolicyVersion uint64        `json:"policy_version"`
			Deadline      time.Time     `json:"deadline_at"`
		}
		if json.Unmarshal(data, &request) != nil || request.RunID != run || request.AttemptID != attempt || request.TenantID != tenant ||
			request.PolicyVersion != 7 || !request.Deadline.Equal(deadline) {
			cancel()
			t.Fatal("external request did not bind the Attempt and AG scope")
		}
		provided := strings.Repeat("x", 43)
		if invalid {
			provided += "\n"
		}
		stage := filepath.Join(path, "pending")
		token := filepath.Join(path, "token")
		if err := os.WriteFile(stage, []byte(provided), 0600); err != nil || os.Rename(stage, token) != nil {
			cancel()
			t.Fatal("could not publish credential")
		}
		got := <-done
		cancel()
		if got.retire == nil {
			t.Fatal("missing request retirement")
		}
		if invalid {
			if got.err == nil || len(got.bearer) != 0 {
				t.Fatal("invalid credential accepted")
			}
		} else {
			_, err := os.Lstat(token)
			if got.err != nil || string(got.bearer) != provided || !os.IsNotExist(err) {
				t.Fatal("scoped credential did not get consumed exactly once")
			}
		}
		if got.retire() != nil {
			t.Fatal("request retirement failed")
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("retired request still exists")
		}
	}
}
