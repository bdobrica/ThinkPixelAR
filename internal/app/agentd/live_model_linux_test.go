package agentd

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/llmgw"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/control"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeevent"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/harness"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
)

// Use a trusted loopback TLS relay for this supervisor test. The Responses
// streams and key operations are live; Kubernetes and the AR stream are apart.
func TestLiveCodexModelContinuation(t *testing.T) {
	binary := os.Getenv("THINKPIXELAR_TEST_CODEX_BINARY")
	base := os.Getenv("THINKPIXELAR_TEST_LLMGW_ADMIN_URL")
	if binary == "" || base == "" {
		t.Skip("set the pinned Codex binary and authorized gateway admin endpoint")
	}
	file, err := os.Open(binary)
	if err != nil {
		t.Fatal("Codex binary unavailable")
	}
	digest := sha256.New()
	_, err = io.Copy(digest, file)
	_ = file.Close()
	if err != nil || hex.EncodeToString(digest.Sum(nil)) != codex.LinuxAMD64SHA256 {
		t.Fatal("expected pinned Linux amd64 executable")
	}
	token, err := os.ReadFile(os.Getenv("THINKPIXELAR_TEST_LLMGW_ADMIN_TOKEN_FILE"))
	if err != nil {
		t.Fatal("gateway admin token file unavailable")
	}
	defer clear(token)
	model := os.Getenv("THINKPIXELAR_TEST_LLMGW_MODEL")
	if model == "" {
		model = "gpt-6-luna"
	}
	keys, err := llmgw.NewKeys(base, model, strings.TrimSpace(string(token)))
	if err != nil {
		t.Fatal(err)
	}
	target, _ := url.Parse(base)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	cert, ca := localModelCertificate(t)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	server.StartTLS()
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	work := t.TempDir()
	const fileText = "ThinkPixelAR approved review context\n"
	if os.WriteFile(filepath.Join(work, "context.txt"), []byte(fileText), 0400) != nil {
		t.Fatal("cannot create test review file")
	}
	nextID := func() primitives.ID {
		id, e := primitives.NewID(time.Now())
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	tenant, sid := nextID(), nextID()
	var restore *codex.RestoreState
	runTurn := func(generation uint64, prompt, want string) {
		t.Helper()
		execution, attempt, sandboxID, handle, op, input := nextID(), nextID(), nextID(), nextID(), nextID(), nextID()
		key, e := keys.Mint(ctx, tenant, execution, time.Now().Add(2*time.Minute))
		if e != nil {
			t.Fatal(e)
		}
		defer func() {
			clear(key.Secret)
			c, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if keys.Revoke(c, key.ID) != nil {
				t.Error("test key revocation failed")
			}
		}()
		p := &Processes{config: HarnessConfig{Argv: append([]string{binary}, codex.Command()[1:]...), WorkingDirectory: work,
			StartTimeoutMS: 10000, StopGraceMS: 1000, KillWaitMS: 1000}, codex: true,
			createThread: true, executeTurn: true, modelEndpoint: strings.Replace(server.URL, "127.0.0.1", "localhost", 1) + "/v1",
			model: model, modelCA: ca, checkpointExport: generation == 1, restore: restore}
		defer func() { _ = p.Shutdown(context.Background(), nil) }()
		id, e := p.startWithModel(ctx, key.Secret)
		if e != nil {
			t.Fatal("Codex model provider initialization failed", e)
		}
		thread := p.current.threadID
		if restore != nil && thread != restore.ThreadID {
			t.Fatal("Codex changed the resumed thread")
		}
		in := control.TurnInput{InputID: input, Classification: runtimeevent.Confidential, Text: prompt}
		if e = p.startTurn(ctx, op, in); e != nil {
			t.Fatal("live turn start failed", e)
		}
		binding := &agentdv1.Binding{TenantId: string(tenant), SessionId: string(sid), ExecutionId: string(execution), AttemptId: string(attempt),
			SandboxBindingId: string(sandboxID), SessionGeneration: generation}
		sum := "sha256:" + codex.LinuxAMD64SHA256
		frame := &agentdv1.Envelope{Binding: binding, OperationId: string(op), HarnessHandle: string(handle), RequestDigest: sum,
			Body: &agentdv1.Envelope_Command{Command: &agentdv1.Command{ConfigurationDigest: sum}}}
		var text strings.Builder
		var finished, usage bool
		for observation := range p.turnObservations(ctx, frame, sum) {
			if observation.err != nil {
				t.Fatal("live turn observation failed", observation.err)
			}
			var o control.TurnEvent
			if json.Unmarshal(observation.frame.GetObservation().Payload, &o) != nil {
				t.Fatal("invalid observation")
			}
			switch o.Type {
			case harness.MessageDelta:
				var d harness.MessageDeltaPayload
				_ = json.Unmarshal(o.Payload, &d)
				text.WriteString(d.Text)
			case harness.UsageObserved:
				usage = true
			case harness.ExecutionCompletionObserved:
				var result harness.ObservationPayload
				_ = json.Unmarshal(o.Payload, &result)
				finished = result.ReasonCode == "completed"
			}
		}
		if !finished || !usage || strings.TrimSpace(text.String()) != want {
			t.Fatal("live turn output did not match the test marker")
		}
		if generation == 1 {
			export, e := p.stopWithCheckpointExport(ctx, id)
			var data control.CheckpointExport
			if e != nil || json.Unmarshal(export, &data) != nil || string(data.Workspace) != fileText || data.Codex.ThreadID != thread {
				t.Fatal("bounded export failed", e)
			}
			restore = &data.Codex
		} else if err := p.Stop(ctx, id); err != nil {
			t.Fatal("resumed child did not stop", err)
		}
		t.Logf("Execution %s finished on Codex thread %s", execution, thread)
	}
	runTurn(1, "Remember the codeword TPBASALT for the next turn. Reply with exactly TPSMOKE. Do not use any tools.", "TPSMOKE")
	runTurn(2, "Return only the codeword from my previous turn. Do not use any tools.", "TPBASALT")
}

func localModelCertificate(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(15 * time.Minute),
		KeyUsage: x509.KeyUsageCertSign}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"localhost"}, NotBefore: template.NotBefore, NotAfter: template.NotAfter,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	ca, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	chain, err := x509.CreateCertificate(rand.Reader, leaf, ca, leafKey.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{chain, raw}, PrivateKey: leafKey}, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))
}
