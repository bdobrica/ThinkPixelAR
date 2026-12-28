package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/config/sessionruntimes"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	canonical "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

func TestDemo001Process(t *testing.T) {
	databaseURL := os.Getenv("THINKPIXELAR_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set THINKPIXELAR_TEST_DATABASE_URL to a disposable migrated PostgreSQL database")
	}
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		t.Fatal("could not configure test database")
	}
	defer db.Close()
	ctx := t.Context()
	tenantID, err := primitives.NewID(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	withTenant := func(t *testing.T, work func(*sql.Tx) error) {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal("could not connect to test database")
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `SELECT set_config('thinkpixelar.tenant_id', $1, true)`, tenantID); err != nil {
			t.Fatal(err)
		}
		if err := work(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	withTenant(t, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO tenants (tenant_id) VALUES ($1)`, tenantID)
		return err
	})

	dir := t.TempDir()
	binary := filepath.Join(dir, "thinkpixelar")
	if output, err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build thinkpixelar: %v\n%s", err, output)
	}
	approval := demoSessionApproval(t)
	configPath := filepath.Join(dir, "service.json")
	writeConfig := func(approval sessionruntimes.LocalApproval) {
		t.Helper()
		data, err := json.Marshal(map[string]any{"local_sessions": approval})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(configPath, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(key[:])
	command := func(ctx context.Context, address, environment string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, binary)
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "THINKPIXELAR_") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
		cmd.Env = append(cmd.Env, "THINKPIXELAR_CONFIG_FILE="+configPath, "THINKPIXELAR_ENVIRONMENT="+environment,
			"THINKPIXELAR_HTTP_LISTEN_ADDRESS="+address, "THINKPIXELAR_DATABASE_URL="+databaseURL,
			"THINKPIXELAR_AUTH_MODE=local", "THINKPIXELAR_AUTH_TOKEN="+token,
			"THINKPIXELAR_AUTH_TENANT_ID="+string(tenantID), "THINKPIXELAR_AUTH_SUBJECT=demo-operator",
			"THINKPIXELAR_AUTH_EXPIRES_AT="+time.Now().UTC().Add(time.Hour).Format(time.RFC3339))
		return cmd
	}
	rejectStartup := func(environment, message string) {
		t.Helper()
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		output, err := command(check, "127.0.0.1:8080", environment).CombinedOutput()
		if err == nil || !bytes.Contains(output, []byte(message)) || bytes.Contains(output, []byte(token)) {
			t.Fatalf("startup did not safely reject the configuration with %q", message)
		}
	}
	writeConfig(approval)
	rejectStartup("production", "local authentication requires development or test environment")
	badApproval := approval
	badApproval.ProfileDigest = sandbox.Digest([]byte("different profile"))
	writeConfig(badApproval)
	rejectStartup("development", sessionruntimes.ErrInvalid.Error())
	writeConfig(approval)

	client := &http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()
	const body = `{"agent_runtime_spec_id":"demo-codex","runtime_profile_id":"coding-homelab-arm64","source":{"kind":"empty"}}`
	var original []byte
	var view sessions.View
	for _, phase := range []string{"create", "restart"} {
		if !t.Run(phase, func(t *testing.T) {
			url := startDemoSessionProcess(t, client, command)
			post := func(credential, body string, status int) ([]byte, http.Header) {
				t.Helper()
				r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/v1/sessions", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				if credential != "" {
					r.Header.Set("Authorization", "Bearer "+credential)
				}
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Idempotency-Key", "demo-001-create-session")
				response, err := client.Do(r)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				data, err := io.ReadAll(response.Body)
				if err != nil || response.StatusCode != status || bytes.Contains(data, []byte(token)) {
					t.Fatalf("POST /v1/sessions returned %d, want %d, read error %v", response.StatusCode, status, err)
				}
				return data, response.Header
			}
			if phase == "create" {
				post("", body, http.StatusUnauthorized)
				post("wrong", body, http.StatusUnauthorized)
				data, headers := post(token, body, http.StatusCreated)
				if err := json.Unmarshal(data, &view); err != nil || view.ID == "" || view.State != "PROVISIONING" || view.AuthorityMode != "local" || view.WorkspaceID == "" {
					t.Fatalf("unexpected Session: %+v, %v", view, err)
				}
				if headers.Get("Location") != "/v1/sessions/"+string(view.ID) || headers.Get("Idempotency-Replayed") != "" {
					t.Fatal("unexpected create headers")
				}
				original = data
			}
			data, headers := post(token, body, http.StatusCreated)
			if !bytes.Equal(data, original) || headers.Get("Idempotency-Replayed") != "true" || headers.Get("Location") != "/v1/sessions/"+string(view.ID) {
				t.Fatal("identical request did not replay the same Session")
			}
			if phase == "restart" {
				post(token, strings.Replace(body, "demo-codex", "other", 1), http.StatusConflict)
				withTenant(t, func(tx *sql.Tx) error {
					_, err := tx.ExecContext(t.Context(), `UPDATE tenants SET status = 'SUSPENDED' WHERE tenant_id = $1`, tenantID)
					return err
				})
				post(token, body, http.StatusForbidden)
			}
		}) {
			return
		}
	}
	var total, matching int
	withTenant(t, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE session_id = $2 AND state = 'PROVISIONING') FROM sessions WHERE tenant_id = $1`, tenantID, view.ID).Scan(&total, &matching)
	})
	if total != 1 || matching != 1 {
		t.Fatalf("durable Session counts total=%d provisioning=%d", total, matching)
	}
	t.Logf("DEMO-001 PASS: Session %s replayed across restart and persisted once in PROVISIONING", view.ID)
}

func startDemoSessionProcess(t *testing.T, client *http.Client, command func(context.Context, string, string) *exec.Cmd) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cmd := command(ctx, address, "development")
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer cancel()
		_ = cmd.Process.Signal(os.Interrupt)
		if err := cmd.Wait(); err != nil {
			t.Error("thinkpixelar stopped unsuccessfully", err)
		}
	})
	url := "http://" + address
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		response, err := client.Get(url + "/readyz")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return url
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("thinkpixelar did not become ready")
	return ""
}

func demoSessionApproval(t *testing.T) sessionruntimes.LocalApproval {
	t.Helper()
	profile, err := os.ReadFile("../../docs/profiles/coding-homelab-arm64.json")
	if err != nil {
		t.Fatal(err)
	}
	var fields struct {
		Implementation json.RawMessage `json:"implementation"`
	}
	if err := json.Unmarshal(profile, &fields); err != nil {
		t.Fatal(err)
	}
	image := sandbox.Digest([]byte("demo-only image reference"))
	manifest := []byte(fmt.Sprintf(`{
		"schema_version":1,"runtime_id":"demo-codex",
		"image":{"reference":"test.invalid/codex@%s","digest":"%s"},
		"adapter":{"kind":"codex","protocol_version":"1.0.0","compatibility":"1.0.0"},
		"entrypoint":{"command":["codex","app-server"]},"durable_vendor_paths":["/state/codex"],
		"workspace_mount":"/workspace","runtime_profile":{"name":"coding-homelab-arm64","minimum_isolation_class":"microvm-strong"},
		"platform":{"os":"linux","architectures":["arm64"]}
	}`, image, image))
	pin := func(raw []byte) string {
		t.Helper()
		normalized, err := canonical.Transform(raw)
		if err != nil {
			t.Fatal(err)
		}
		return sandbox.Digest(normalized)
	}
	return sessionruntimes.LocalApproval{
		RuntimeID: "demo-codex", AgentID: "codex", AgentVersionID: "demo-v1",
		Manifest: manifest, ManifestDigest: pin(manifest), Profile: profile, ProfileDigest: pin(profile),
		Implementation:      json.RawMessage(fmt.Sprintf(`{"references":%s,"scope":"session-creation-test"}`, fields.Implementation)),
		QualificationDigest: sandbox.Digest([]byte("fixture approval only")), PolicyDigest: sandbox.Digest([]byte("fixture policy only")),
	}
}
