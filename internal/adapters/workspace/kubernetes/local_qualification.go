package kubernetes

import (
	"context"

	"github.com/bdobrica/ThinkPixelAR/internal/ports/workspace"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

type LocalQualification struct {
	NamespaceUID, RuntimeClass, RuntimeClassUID, RuntimeHandler string
	StorageClass, StorageClassUID, StorageProvisioner           string
}

// VerifyLocalQualification validates the operator-selected local volume lane
// before any storage mutation. It does not qualify an Execution Sandbox.
func VerifyLocalQualification(ctx context.Context, client dynamic.Interface, namespace string, q LocalQualification) error {
	if q.NamespaceUID == "" || q.RuntimeClass == "" || q.RuntimeClassUID == "" || q.RuntimeHandler == "" ||
		q.StorageClass == "" || q.StorageClassUID == "" || q.StorageProvisioner == "" {
		return workspace.ErrUnsupported
	}
	ns, err := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}).Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || string(ns.GetUID()) != q.NamespaceUID || ns.GetDeletionTimestamp() != nil ||
		ns.GetLabels()["pod-security.kubernetes.io/enforce"] != "restricted" {
		return workspace.ErrUnsupported
	}
	rc, err := client.Resource(schema.GroupVersionResource{Group: "node.k8s.io", Version: "v1", Resource: "runtimeclasses"}).Get(ctx, q.RuntimeClass, metav1.GetOptions{})
	if err != nil || string(rc.GetUID()) != q.RuntimeClassUID || rc.Object["handler"] != q.RuntimeHandler || rc.GetDeletionTimestamp() != nil {
		return workspace.ErrUnsupported
	}
	sc, err := client.Resource(schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}).Get(ctx, q.StorageClass, metav1.GetOptions{})
	if err != nil || string(sc.GetUID()) != q.StorageClassUID || sc.Object["provisioner"] != q.StorageProvisioner ||
		sc.Object["volumeBindingMode"] != "WaitForFirstConsumer" || sc.GetDeletionTimestamp() != nil {
		return workspace.ErrUnsupported
	}
	return nil
}
