package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Run the actual entrypoint in a child so signals, environment loading and the
// authentication hook are exercised without replacing service dependencies.
func TestLocalAPIProcess(t *testing.T) {
	const child = "THINKPIXELAR_TEST_API_CHILD"
	if os.Getenv(child) == "1" {
		main()
		os.Exit(0)
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(key[:])
	for _, mode := range []string{"disabled", "local", "production-local"} {
		t.Run(mode, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address := listener.Addr().String()
			_ = listener.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLocalAPIProcess$")
			for _, e := range os.Environ() {
				if !strings.HasPrefix(e, "THINKPIXELAR_") {
					cmd.Env = append(cmd.Env, e)
				}
			}
			cmd.Env = append(cmd.Env, child+"=1", "THINKPIXELAR_HTTP_LISTEN_ADDRESS="+address)
			if mode != "disabled" {
				cmd.Env = append(cmd.Env,
					"THINKPIXELAR_AUTH_MODE=local", "THINKPIXELAR_AUTH_TOKEN="+token,
					"THINKPIXELAR_AUTH_TENANT_ID=018bcfe5-6800-7000-8000-000000000001",
					"THINKPIXELAR_AUTH_SUBJECT=demo-operator",
					"THINKPIXELAR_AUTH_EXPIRES_AT="+time.Now().UTC().Add(time.Hour).Format(time.RFC3339))
			}
			if mode == "production-local" {
				cmd.Env = append(cmd.Env, "THINKPIXELAR_ENVIRONMENT=production")
				output, err := cmd.CombinedOutput()
				if err == nil || !bytes.Contains(output, []byte("local authentication requires development or test environment")) {
					t.Fatal("production did not reject local mode at startup")
				}
				if bytes.Contains(output, []byte(token)) {
					t.Fatal("token leaked in startup failure")
				}
				return
			}
			var logs bytes.Buffer
			cmd.Stdout, cmd.Stderr = &logs, &logs
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			defer func() {
				if !waited {
					cancel()
					_ = cmd.Wait()
				}
			}()
			client := &http.Client{Timeout: time.Second}
			ready := false
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
				response, err := client.Get("http://" + address + "/livez")
				if err == nil {
					_ = response.Body.Close()
					ready = response.StatusCode == 200
					if ready {
						break
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			if !ready {
				t.Fatal("service did not start")
			}
			for _, credential := range []string{"", "wrong", token} {
				r, err := http.NewRequest("POST", "http://"+address+"/v1/sessions", nil)
				if err != nil {
					t.Fatal(err)
				}
				if credential != "" {
					r.Header.Set("Authorization", "Bearer "+credential)
				}
				response, err := client.Do(r)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(response.Body)
				_ = response.Body.Close()
				want := 401
				// Authentication succeeds, but the binary has no Session service yet.
				if mode == "local" && credential == token {
					want = 503
				}
				if err != nil || response.StatusCode != want {
					t.Fatalf("status=%d want=%d", response.StatusCode, want)
				}
				if bytes.Contains(body, []byte(token)) {
					t.Fatal("token leaked in response")
				}
			}
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			waited = true
			if err != nil {
				t.Fatal("service shutdown failed", err)
			}
			if strings.Contains(logs.String(), token) {
				t.Fatal("token leaked in logs")
			}
			if mode == "local" && !strings.Contains(logs.String(), "local API authentication enabled") {
				t.Fatal("local mode warning missing")
			}
		})
	}
}
