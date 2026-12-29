//go:build linux

package sessionresume

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
)

func TestScratchUsesOperatorManagedMount(t *testing.T) {
	bin := t.TempDir()
	const ssh = `#!/bin/sh
for resume_command do :; done
case "$resume_command" in
  *"'get' 'pvc' 'resume-candidate-scratch'"*)
    printf '%s\n' '{"metadata":{"uid":"claim-uid","ownerReferences":[{"uid":"pod-uid","controller":true}]},"spec":{"volumeName":"scratch-pv","storageClassName":"bounded-scratch"},"status":{"phase":"Bound","capacity":{"storage":"32Mi"}}}' ;;
  *"'get' 'pv' 'scratch-pv'"*)
    printf '{"metadata":{"uid":"volume-uid"},"spec":{"claimRef":{"uid":"claim-uid"},"capacity":{"storage":"32Mi"},"storageClassName":"bounded-scratch","local":{"path":"%s"}}}\n' "$RESUME_TEST_MOUNT" ;;
  "'sudo' 'python3' '-' '$RESUME_TEST_MOUNT'")
    printf '%s\n' "$RESUME_TEST_PROOF" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(ssh), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	bundle := &Bundle{config: Config{
		SSH: "control", WorkerSSH: "worker", Namespace: "resume-test",
		ScratchRoot: "/var/lib/resume-scratch", ScratchStorageClass: "bounded-scratch", ScratchBytes: 32 << 20,
	}}
	intent := sessions.ResumeIntent{SandboxID: "candidate"}
	for _, tc := range []struct {
		name, mount, proof string
		wantErr            error
	}{
		{"operator-selected name", "/var/lib/resume-scratch/volume-42", "bounded", nil},
		{"outside scratch root", "/var/lib/other/volume-42", "bounded", workspace.ErrIntegrity},
		{"unverified mount", "/var/lib/resume-scratch/volume-42", "unverified", workspace.ErrIntegrity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RESUME_TEST_MOUNT", tc.mount)
			t.Setenv("RESUME_TEST_PROOF", tc.proof)
			claim, volume, err := bundle.scratch(t.Context(), intent, "pod-uid")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("scratch error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && (claim != "claim-uid" || volume != "volume-uid") {
				t.Fatalf("scratch identity = %q, %q", claim, volume)
			}
		})
	}
}
