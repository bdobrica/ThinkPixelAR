package agentsandbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func TestSubstrateFreshEvidenceAndLiveIdentity(t *testing.T) {
	for _, tc := range []struct {
		name           string
		profileName    string
		arch           string
		node           string
		runtimeClass   string
		runtimeHandler string
		storageClass   string
		cpuMillis      int64
		memoryBytes    int64
		maxProcs       int64
		scratchBytes   int64
		scratchQty     string
		overheadCPU    string
		overheadCPUMs  int64
		overheadMem    string
		overheadMemB   int64
	}{
		{
			name: "arm64-bounded", profileName: "coding-arm64-fixture", arch: "arm64", node: "worker-arm64",
			runtimeClass: "kata-qemu-bounded", runtimeHandler: "kata-qemu-bounded", storageClass: "bounded-scratch-v1",
			cpuMillis: 1000, memoryBytes: 536870912, maxProcs: 128, scratchBytes: 33554432, scratchQty: "32Mi",
			overheadCPU: "250m", overheadCPUMs: 250, overheadMem: "2304Mi", overheadMemB: 2415919104,
		},
		{
			name: "amd64-medium", profileName: "coding-medium-secure", arch: "amd64", node: "worker-amd64",
			runtimeClass: "kata-qemu-standard", runtimeHandler: "kata-qemu", storageClass: "scratch-nvme-v1",
			cpuMillis: 2000, memoryBytes: 2147483648, maxProcs: 256, scratchBytes: 67108864, scratchQty: "64Mi",
			overheadCPU: "500m", overheadCPUMs: 500, overheadMem: "1Gi", overheadMemB: 1073741824,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, b, pod := secureFixture(t)
			b.Request.Profile.Name = tc.profileName
			b.Request.Profile.Platform.Architectures = []string{tc.arch}
			b.Request.Runtime.Architecture = tc.arch
			b.Request.Profile.Resources.CPU.Limit = tc.cpuMillis
			b.Request.Profile.Resources.Memory.Limit = tc.memoryBytes
			b.Request.Profile.Resources.MaxProcesses = tc.maxProcs
			pod.Spec.NodeName = tc.node
			class := tc.runtimeClass
			pod.Spec.RuntimeClassName = &class
			digest := "sha256:" + strings.Repeat("a", 64)
			pod.Status.ContainerStatuses[0].ImageID = digest
			for i := range pod.Spec.Volumes {
				if pod.Spec.Volumes[i].Name == "tmp" {
					pod.Spec.Volumes[i].VolumeSource = v1.VolumeSource{Ephemeral: &v1.EphemeralVolumeSource{VolumeClaimTemplate: &v1.PersistentVolumeClaimTemplate{Spec: scratchClaim(tc.storageClass, tc.scratchBytes)}}}
				}
			}
			pin := SubstratePin{
				Node: tc.node, NodeUID: "node-uid", Architecture: tc.arch,
				RuntimeClass: tc.runtimeClass, RuntimeClassUID: "class-uid", RuntimeHandler: tc.runtimeHandler,
				OverheadCPUMillis: tc.overheadCPUMs, OverheadMemoryBytes: tc.overheadMemB,
				ScratchBytes: tc.scratchBytes, Artifacts: map[string]string{},
			}
			for _, key := range []string{"qemu", "kernel", "image", "runtime", "configuration", "cni"} {
				pin.Artifacts[key] = digest
			}
			now := time.Now()
			e := SubstrateEvidence{
				Version: 1, ObservedAt: now.Add(-time.Second), ExpiresAt: now.Add(20 * time.Second),
				Scope: b.Request.Scope, RequestDigest: b.Request.Operation.Digest,
				ProviderReference: b.ProviderReference, PodUID: string(pod.UID),
				ContainerID: pod.Status.ContainerStatuses[0].ContainerID,
				NodeUID:     pin.NodeUID, RuntimeClassUID: pin.RuntimeClassUID, Handler: tc.runtimeHandler,
				Artifacts: pin.Artifacts, CRISandboxID: "cri-instance", QEMUPID: 12, QEMUStartTicks: 123,
				KVMDescriptor: "anon_inode:kvm-vm", ImageReference: b.Request.Runtime.Image,
				ImageManifest: digest, Architecture: tc.arch,
				CPUQuota: tc.cpuMillis * 100, CPUPeriod: 100000, MemoryMax: tc.memoryBytes,
				HardNProc: tc.maxProcs, ScratchBytes: tc.scratchBytes,
				WorkspaceReference: b.Request.Workspace.Reference,
				NetworkMeasurement: digest, MountMeasurement: digest, ResourceMeasurement: digest,
			}
			objects := map[string]any{
				"/api/v1/nodes/" + tc.node:                     &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: pin.Node, UID: types.UID(pin.NodeUID)}, Status: v1.NodeStatus{NodeInfo: v1.NodeSystemInfo{Architecture: tc.arch}, Conditions: []v1.NodeCondition{{Type: v1.NodeReady, Status: v1.ConditionTrue}}}},
				"/apis/node.k8s.io/v1/runtimeclasses/" + class: &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: class, UID: types.UID(pin.RuntimeClassUID)}, Handler: tc.runtimeHandler, Overhead: &nodev1.Overhead{PodFixed: v1.ResourceList{v1.ResourceCPU: resource.MustParse(tc.overheadCPU), v1.ResourceMemory: resource.MustParse(tc.overheadMem)}}},
			}
			add := func(resourceName, namespace, name string, obj any) {
				prefix := "/api/v1/"
				if resourceName == "networkpolicies" {
					prefix = "/apis/networking.k8s.io/v1/"
				}
				if namespace != "" {
					prefix += "namespaces/" + namespace + "/"
				}
				objects[prefix+resourceName+"/"+name] = obj
				e.LiveObjects = append(e.LiveObjects, SubstrateObject{Resource: resourceName, Namespace: namespace, Name: name, UID: name + "-uid", ResourceVersion: "1"})
			}
			add("namespaces", "", pod.Namespace, map[string]any{"metadata": map[string]string{"name": pod.Namespace, "uid": pod.Namespace + "-uid", "resourceVersion": "1"}})
			add("networkpolicies", pod.Namespace, "isolation", map[string]any{"metadata": map[string]string{"name": "isolation", "namespace": pod.Namespace, "uid": "isolation-uid", "resourceVersion": "1"}})
			for _, volume := range pod.Spec.Volumes {
				name := ""
				if volume.PersistentVolumeClaim != nil {
					name = volume.PersistentVolumeClaim.ClaimName
				}
				if volume.Name == "tmp" {
					name = pod.Name + "-tmp"
				}
				if name == "" {
					continue
				}
				claim := &v1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: pod.Namespace, UID: types.UID(name + "-uid"), ResourceVersion: "1"}, Spec: scratchClaim(tc.storageClass, tc.scratchBytes), Status: v1.PersistentVolumeClaimStatus{Phase: v1.ClaimBound, Capacity: v1.ResourceList{v1.ResourceStorage: resource.MustParse(tc.scratchQty)}}}
				claim.Spec.VolumeName = name + "-pv"
				if volume.Name == "tmp" {
					yes := true
					claim.OwnerReferences = []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID, Controller: &yes}}
				}
				pv := &v1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: claim.Spec.VolumeName, UID: types.UID(claim.Spec.VolumeName + "-uid"), ResourceVersion: "1"}, Spec: v1.PersistentVolumeSpec{ClaimRef: &v1.ObjectReference{Name: name, Namespace: pod.Namespace, UID: claim.UID}, StorageClassName: tc.storageClass, Capacity: v1.ResourceList{v1.ResourceStorage: resource.MustParse(tc.scratchQty)}}, Status: v1.PersistentVolumeStatus{Phase: v1.VolumeBound}}
				add("persistentvolumeclaims", pod.Namespace, name, claim)
				add("persistentvolumes", "", pv.Name, pv)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				o, ok := objects[r.URL.Path]
				if !ok {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				raw, _ := json.Marshal(o)
				var object map[string]any
				_ = json.Unmarshal(raw, &object)
				object["apiVersion"] = "v1"
				for resource, kind := range map[string]string{"nodes": "Node", "runtimeclasses": "RuntimeClass", "persistentvolumeclaims": "PersistentVolumeClaim", "persistentvolumes": "PersistentVolume", "networkpolicies": "NetworkPolicy"} {
					if strings.Contains(r.URL.Path, "/"+resource+"/") {
						object["kind"] = kind
					}
				}
				if object["kind"] == nil {
					object["kind"] = "Namespace"
				}
				if strings.Contains(r.URL.Path, "/apis/node.k8s.io/") {
					object["apiVersion"] = "node.k8s.io/v1"
				}
				if strings.Contains(r.URL.Path, "/apis/networking.k8s.io/") {
					object["apiVersion"] = "networking.k8s.io/v1"
				}
				_ = json.NewEncoder(w).Encode(object)
			}))
			defer server.Close()
			client, err := dynamic.NewForConfig(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			verifier, err := NewSubstrateVerifier(client, root, pin)
			if err != nil {
				t.Fatal(err)
			}
			defer verifier.Close()
			ctx := context.Background()
			if verifier.Verify(ctx, b, pod) == nil {
				t.Fatal("missing evidence admitted")
			}
			publish := func(value SubstrateEvidence) {
				raw, _ := json.Marshal(value)
				if err := os.WriteFile(filepath.Join(root, string(pod.UID)+".json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			publish(e)
			if err := verifier.check(b, pod, e, time.Now()); err != nil {
				t.Fatal("receipt tuple", err)
			}
			if err := verifier.Verify(ctx, b, pod); err != nil {
				t.Fatal("valid fixture evidence rejected", err)
			}
			for name, mutate := range map[string]func(*SubstrateEvidence){
				"expired":               func(e *SubstrateEvidence) { e.ExpiresAt = now.Add(-time.Second) },
				"future":                func(e *SubstrateEvidence) { e.ObservedAt = now.Add(time.Minute) },
				"unbounded freshness":   func(e *SubstrateEvidence) { e.ExpiresAt = now.Add(time.Hour) },
				"pod replacement":       func(e *SubstrateEvidence) { e.PodUID = "other" },
				"container replacement": func(e *SubstrateEvidence) { e.ContainerID = "other" },
				"binding":               func(e *SubstrateEvidence) { e.Scope.Generation++ },
				"node":                  func(e *SubstrateEvidence) { e.NodeUID = "other" },
				"image":                 func(e *SubstrateEvidence) { e.ImageManifest = "sha256:" + strings.Repeat("b", 64) },
				"runtime":               func(e *SubstrateEvidence) { e.Handler = "runc" },
				"resource":              func(e *SubstrateEvidence) { e.HardNProc = 0 },
				"mount proof":           func(e *SubstrateEvidence) { e.MountMeasurement = "" },
				"missing api proof":     func(e *SubstrateEvidence) { e.LiveObjects = e.LiveObjects[:len(e.LiveObjects)-1] },
				"api drift":             func(e *SubstrateEvidence) { e.LiveObjects[0].ResourceVersion = "old" },
			} {
				t.Run(name, func(t *testing.T) {
					raw, _ := json.Marshal(e)
					var bad SubstrateEvidence
					_ = json.Unmarshal(raw, &bad)
					mutate(&bad)
					publish(bad)
					if verifier.Verify(ctx, b, pod) == nil {
						t.Fatal("bad evidence accepted")
					}
				})
			}
			publish(e)
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if verifier.Verify(cancelled, b, pod) == nil {
				t.Fatal("cancelled observation accepted")
			}
			// A revoked/changed API revision cannot be hidden by replaying a fresh receipt.
			e.LiveObjects[0].UID = "old"
			publish(e)
			if verifier.Verify(ctx, b, pod) == nil {
				t.Fatal("recreated namespace accepted")
			}
		})
	}
}
