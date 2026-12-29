//go:build linux

package sessionresume

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/harness/codex"
	checkpoints "github.com/bdobrica/ThinkPixelAR/internal/app/checkpoint"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	domain "github.com/bdobrica/ThinkPixelAR/internal/domain/session"
	port "github.com/bdobrica/ThinkPixelAR/internal/ports/checkpoint"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	canonical "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

func bundleFixture(t *testing.T) (string, Config) {
	return bundleFixtureForProfile(t, "../../../docs/profiles/coding-medium-secure.json", "amd64", false)
}

func bundleFixtureForProfile(t *testing.T, profilePath, arch string, handoff bool) (string, Config) {
	t.Helper()
	dir := t.TempDir()
	id, _ := primitives.NewID(time.Now())
	image := "test.invalid/codex@" + sandbox.Digest([]byte("image"))
	spec, _ := json.Marshal(map[string]any{"image": map[string]string{"reference": image}})
	profileRaw, e := os.ReadFile(profilePath)
	if e != nil {
		t.Fatal(e)
	}
	var p map[string]any
	if e = json.Unmarshal(profileRaw, &p); e != nil {
		t.Fatal(e)
	}
	offlinePolicyRef := "operator-offline-v1"
	p["network"].(map[string]any)["profile"] = "none"
	p["implementation"].(map[string]any)["network_policy_ref"] = offlinePolicyRef
	offlineRaw, _ := json.Marshal(p)
	offlineBytes, e := canonical.Transform(offlineRaw)
	if e != nil {
		t.Fatal(e)
	}
	offlineDigest := sandbox.Digest(offlineBytes)
	activeProfile := offlineBytes
	if handoff {
		p["network"].(map[string]any)["profile"] = "thinkpixel-only"
		p["implementation"].(map[string]any)["network_policy_ref"] = "operator-gateway-v1"
		raw, _ := json.Marshal(p)
		activeProfile, e = canonical.Transform(raw)
		if e != nil {
			t.Fatal(e)
		}
	}
	adapterBuild, ok := codex.PinnedSHA256(arch)
	if !ok {
		t.Fatal("unsupported test arch")
	}
	binding := domain.RuntimeBinding{AuthorityMode: "LOCAL", AuthorityNamespace: "thinkpixelar/local", RuntimeSpec: spec, RuntimeSpecDigest: sandbox.Digest(spec), RuntimeProfileSnapshot: activeProfile, RuntimeProfileDigest: sandbox.Digest(activeProfile)}
	m := manifest{Runtime: checkpoints.RuntimeManifest{SpecDigest: checkpoints.Digest(binding.RuntimeSpecDigest), ProfileDigest: checkpoints.Digest(binding.RuntimeProfileDigest), AdapterKind: "codex", Protocol: port.VersionedName{Name: "app-server", Version: "v2"}, StateFormat: port.VersionedName{Name: "codex", Version: "v1"}, AdapterVersion: codex.Version, AdapterBuild: adapterBuild}, Workspace: checkpoints.WorkspaceManifest{Root: checkpoints.Digest(sandbox.Digest([]byte("workspace")))}}
	for _, name := range []string{"workspace", "restore", "rollout"} {
		if e = os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
		if name != "workspace" {
			m.Vendors = append(m.Vendors, port.VendorObject{ID: name, Format: port.VersionedName{Name: "codex", Version: "v1"}, Algorithm: "sha-256", Digest: checkpoints.Digest(sandbox.Digest([]byte(name))), Size: int64(len(name))})
		}
	}
	raw, _ := json.Marshal(m)
	c := Config{
		Version: 1, Enabled: true, ExpiresAt: time.Now().Add(time.Hour),
		Request: sessions.ResumeRequest{Caller: sessions.Caller{TenantID: id, PrincipalDigest: sandbox.Digest([]byte("principal"))}, SessionID: id, OperationID: id, CheckpointID: id},
		Binding: binding, Manifest: raw, PublicKey: make([]byte, ed25519.PublicKeySize), Issuer: "test", KeyID: "test",
		Directory: dir, SSH: "control-ssh", WorkerSSH: "worker-ssh", Namespace: "resume-test", NamespaceUID: "ns-uid", Image: image,
		Node: "worker-01", Architecture: arch, RuntimeClass: "kata-qemu-bounded", RuntimeHandler: "kata-qemu-bounded",
		StorageClass: "local-storage", ScratchStorageClass: "bounded-scratch-v1", ScratchBytes: 32 << 20, ScratchRoot: "/var/lib/thinkpixelar-scratch",
		UserID: 65532, GroupID: 65532, OfflineProfileDigest: offlineDigest, OfflineNetworkPolicyRef: offlinePolicyRef, Handoff: handoff,
	}
	path := filepath.Join(dir, "config.json")
	writeApproval(t, path, c)
	return path, c
}
func writeApproval(t *testing.T, path string, c Config) {
	t.Helper()
	raw, e := json.Marshal(c)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestBundleCurrentApprovalAndObjectIntegrity(t *testing.T) {
	path, c := bundleFixture(t)
	b, e := Load(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = b.Access(context.Background(), c.Request); e != nil {
		t.Fatal(e)
	}
	if _, e = b.object("workspace"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(c.Directory, "workspace"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = b.object("workspace"); e == nil {
		t.Fatal("changed export accepted")
	}
	c.Enabled = false
	writeApproval(t, path, c)
	if b.Access(context.Background(), c.Request) == nil {
		t.Fatal("revoked approval accepted")
	}
}
func TestBundleHandoffWorksAcrossProfiles(t *testing.T) {
	for _, tc := range []struct {
		name, profile, arch string
	}{
		{"amd64-medium", "../../../docs/profiles/coding-medium-secure.json", "amd64"},
		{"arm64-homelab-test-profile", "../../../docs/profiles/coding-homelab-arm64.json", "arm64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, c := bundleFixtureForProfile(t, tc.profile, tc.arch, true)
			b, err := Load(path)
			if err != nil {
				t.Fatalf("handoff bundle rejected: %v", err)
			}
			if b.config.Architecture != tc.arch || b.profile.Resources.Memory.Limit <= 0 {
				t.Fatal("profile not bound to bundle")
			}
			if err := b.Access(context.Background(), c.Request); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestBundleRejectsSubstitutionAndPublicFiles(t *testing.T) {
	for _, mutation := range []string{"image", "runtime", "profile", "mode", "tenant", "permissions", "expiry"} {
		t.Run(mutation, func(t *testing.T) {
			path, c := bundleFixture(t)
			b, e := Load(path)
			if e != nil {
				t.Fatal(e)
			}
			switch mutation {
			case "image":
				c.Image = "other.invalid/codex@" + sandbox.Digest([]byte("other"))
			case "runtime":
				c.Binding.RuntimeSpec = []byte(`{}`)
			case "profile":
				c.Binding.RuntimeProfileDigest = sandbox.Digest([]byte("other"))
			case "mode":
				c.Binding.AuthorityMode = "AG"
			case "tenant":
				c.Request.Caller.TenantID, _ = primitives.NewID(time.Now())
			case "expiry":
				c.ExpiresAt = time.Now().Add(-time.Second)
			}
			writeApproval(t, path, c)
			if mutation == "permissions" {
				if e = os.Chmod(path, 0644); e != nil {
					t.Fatal(e)
				}
			}
			if b.Access(context.Background(), b.Request()) == nil {
				t.Fatal("changed authorization accepted")
			}
		})
	}
}
func TestProbeConfigDoesNotEnableForwardWork(t *testing.T) {
	path, c := bundleFixture(t)
	b, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	id := c.Request.SessionID
	for _, generation := range []int64{0, 1} {
		i := sessions.ResumeIntent{Request: c.Request, BootstrapID: id, SandboxID: id, ExecutionGeneration: generation}
		if e := b.probeConfig(i).Validate(); e != nil {
			t.Fatal(generation, e)
		}
	}
}
func TestSubsetRejectsAdditionalContainersAndChangedMounts(t *testing.T) {
	path, _ := bundleFixture(t)
	b, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := normalized(b.spec("candidate"))
	changed := normalized(b.spec("candidate")).(map[string]any)
	changed["containers"] = append(changed["containers"].([]any), map[string]any{"name": "extra"})
	if subset(want, changed) {
		t.Fatal("extra container accepted")
	}
	if !subset(want, normalized(b.spec("candidate"))) {
		t.Fatal("same blueprint rejected")
	}
}

func TestPolicyUsesCanonicalDatabaseRuntime(t *testing.T) {
	path, c := bundleFixture(t)
	b, e := Load(path)
	if e != nil {
		t.Fatal(e)
	}
	i := sessions.ResumeIntent{Runtime: c.Binding, Manifest: c.Manifest}
	var value any
	if e = json.Unmarshal(i.Runtime.RuntimeSpec, &value); e != nil {
		t.Fatal(e)
	}
	i.Runtime.RuntimeSpec, e = json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = b.Policy(context.Background(), i); e != nil {
		t.Fatal("equivalent JSONB runtime rejected", e)
	}
}

func TestBundleRejectsUnknownAdapterProtocol(t *testing.T) {
	path, c := bundleFixture(t)
	var m manifest
	if err := json.Unmarshal(c.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	m.Runtime.Protocol.Version = "unknown"
	c.Manifest, _ = json.Marshal(m)
	writeApproval(t, path, c)
	if _, err := Load(path); err == nil {
		t.Fatal("unknown protocol accepted")
	}
}
