package kubernetes

import (
	"context"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// StateStagerConfig configures the bounded Kubernetes Pod that stages signed
// checkpoint vendor state onto a Session's /state PVC before restored compute
// mounts it.
type StateStagerConfig struct {
	Namespace    string
	Image        string
	RuntimeClass string
	UID, GID     int64
}

// StateStager stages verified checkpoint rollout state onto a workspace state PVC.
type StateStager struct {
	client dynamic.Interface
	config StateStagerConfig
}

// NewStateStager validates and constructs a StateStager.
func NewStateStager(client dynamic.Interface, cfg StateStagerConfig) (*StateStager, error) {
	if client == nil || cfg.Namespace == "" || cfg.Image == "" || cfg.RuntimeClass == "" || cfg.UID <= 0 || cfg.GID <= 0 {
		return nil, workspace.ErrInvalid
	}
	return &StateStager{client: client, config: cfg}, nil
}

// StageState writes rollout.jsonl and restore.json onto the workspace's /state
// PVC via an ephemeral non-root Pod and waits for the Pod to disappear so the
// RWO claim is released before replacement compute starts.
func (s *StateStager) StageState(ctx context.Context, workspaceID, executionID primitives.ID, rolloutSHA string, rollout, restoreMeta []byte) error {
	if s == nil || s.client == nil || s.config.Namespace == "" || s.config.Image == "" || s.config.RuntimeClass == "" || s.config.UID <= 0 || s.config.GID <= 0 {
		return workspace.ErrUnavailable
	}
	ns := s.config.Namespace
	stateClaim := "ar-state-" + string(workspaceID)
	name := "ar-restore-" + string(executionID)
	secretsAPI := s.client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace(ns)
	podsAPI := s.client.Resource(podsResource).Namespace(ns)

	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = podsAPI.Delete(cleanCtx, name, metav1.DeleteOptions{})
		_ = secretsAPI.Delete(cleanCtx, name, metav1.DeleteOptions{})
	}()

	immutable := true
	sec := &v1.Secret{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ns,
			Labels:    map[string]string{"thinkpixel.io/execution": string(executionID)},
		},
		Immutable: &immutable,
		Type:      v1.SecretTypeOpaque,
		Data: map[string][]byte{
			"rollout.jsonl": rollout,
			"restore.json":  restoreMeta,
		},
	}
	rawSec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(sec)
	if err != nil {
		return workspace.ErrInvalid
	}
	_ = secretsAPI.Delete(ctx, name, metav1.DeleteOptions{})
	if _, err := secretsAPI.Create(ctx, &unstructured.Unstructured{Object: rawSec}, metav1.CreateOptions{}); err != nil {
		return workspace.ErrUnavailable
	}

	no, yes := false, true
	deadline := int64(180)
	mode := int32(0440)
	rc := s.config.RuntimeClass
	uid, gid := s.config.UID, s.config.GID
	pod := &v1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ns,
			Labels:    map[string]string{"thinkpixel.io/execution": string(executionID)},
		},
		Spec: v1.PodSpec{
			RuntimeClassName:             &rc,
			RestartPolicy:                v1.RestartPolicyNever,
			ActiveDeadlineSeconds:        &deadline,
			AutomountServiceAccountToken: &no,
			EnableServiceLinks:           &no,
			SecurityContext: &v1.PodSecurityContext{
				RunAsNonRoot:   &yes,
				RunAsUser:      &uid,
				RunAsGroup:     &gid,
				FSGroup:        &gid,
				SeccompProfile: &v1.SeccompProfile{Type: v1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []v1.Container{{
				Name:            "restore",
				Image:           s.config.Image,
				ImagePullPolicy: v1.PullIfNotPresent,
				Command: []string{
					"/bin/sh", "-ec",
					`umask 077
rm -f /state/rollout.jsonl /state/restore.json
cat /source/rollout.jsonl > /state/rollout.jsonl
cat /source/restore.json > /state/restore.json
test "$(sha256sum /state/rollout.jsonl | cut -d ' ' -f1)" = "$1"
sync`,
					"restore", rolloutSHA,
				},
				SecurityContext: &v1.SecurityContext{
					AllowPrivilegeEscalation: &no,
					ReadOnlyRootFilesystem:   &yes,
					Capabilities:             &v1.Capabilities{Drop: []v1.Capability{"ALL"}},
				},
				Resources: v1.ResourceRequirements{
					Requests: v1.ResourceList{v1.ResourceCPU: resource.MustParse("10m"), v1.ResourceMemory: resource.MustParse("16Mi")},
					Limits:   v1.ResourceList{v1.ResourceCPU: resource.MustParse("100m"), v1.ResourceMemory: resource.MustParse("64Mi")},
				},
				VolumeMounts: []v1.VolumeMount{
					{Name: "state", MountPath: "/state"},
					{Name: "source", MountPath: "/source", ReadOnly: true},
				},
			}},
			Volumes: []v1.Volume{
				{Name: "state", VolumeSource: v1.VolumeSource{PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: stateClaim}}},
				{Name: "source", VolumeSource: v1.VolumeSource{Secret: &v1.SecretVolumeSource{SecretName: name, DefaultMode: &mode, Optional: &no}}},
			},
		},
	}
	rawPod, err := runtime.DefaultUnstructuredConverter.ToUnstructured(pod)
	if err != nil {
		return workspace.ErrInvalid
	}
	_ = podsAPI.Delete(ctx, name, metav1.DeleteOptions{})
	if _, err := podsAPI.Create(ctx, &unstructured.Unstructured{Object: rawPod}, metav1.CreateOptions{}); err != nil {
		return workspace.ErrUnavailable
	}

	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			obj, err := podsAPI.Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return workspace.ErrUnavailable
			}
			var cur v1.Pod
			if runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &cur) != nil {
				return workspace.ErrIntegrity
			}
			if cur.Status.Phase == v1.PodFailed {
				return workspace.ErrIntegrity
			}
			if cur.Status.Phase == v1.PodSucceeded {
				if err := podsAPI.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
					return workspace.ErrUnavailable
				}
				// Wait for the staging Pod to disappear so the RWO /state PVC is released
				// before Generation 2 Kata compute mounts it.
				for {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-tick.C:
						if _, err := podsAPI.Get(ctx, name, metav1.GetOptions{}); apierrors.IsNotFound(err) {
							return nil
						}
					}
				}
			}
		}
	}
}
