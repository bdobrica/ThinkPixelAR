package kubernetes

import (
	"context"
	"errors"
	"testing"

	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func TestNewStateStagerValidation(t *testing.T) {
	client, err := dynamic.NewForConfig(&rest.Config{Host: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatalf("create dynamic client: %v", err)
	}
	valid := StateStagerConfig{
		Namespace:    "agents",
		Image:        "quay.io/bdobrica/thinkpixelar-codex@sha256:0000000000000000000000000000000000000000000000000000000000000000",
		RuntimeClass: "kata",
		UID:          65532,
		GID:          65532,
	}
	if _, err := NewStateStager(client, valid); err != nil {
		t.Fatalf("expected valid StateStager, got %v", err)
	}
	if _, err := NewStateStager(nil, valid); !errors.Is(err, workspace.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for nil client, got %v", err)
	}
	bad := valid
	bad.UID = 0
	if _, err := NewStateStager(client, bad); !errors.Is(err, workspace.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for non-positive UID, got %v", err)
	}
	var nilStager *StateStager
	if err := nilStager.StageState(context.Background(), "ws", "ex", "sha", nil, nil); !errors.Is(err, workspace.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for nil receiver, got %v", err)
	}
}
