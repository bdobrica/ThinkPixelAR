package agentsandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/ports/sandbox"
	v1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// SubstratePin is reviewed operator configuration describing the target
// Kubernetes worker and Kata runtime substrate. It is never learned from a
// receipt or workload.
type SubstratePin struct {
	Node, NodeUID       string
	Architecture        string
	RuntimeClass        string
	RuntimeClassUID     string
	RuntimeHandler      string
	OverheadCPUMillis   int64
	OverheadMemoryBytes int64
	ScratchBytes        int64
	Artifacts           map[string]string // qemu, kernel, image, runtime, configuration, cni
}

// SubstrateEvidence is a short-lived trusted operator observation. It must be
// collected outside the workload, published atomically in the protected evidence
// directory, and never manufactured from PodSpec or agentd reports.
type SubstrateEvidence struct {
	Version                                               int
	ObservedAt, ExpiresAt                                 time.Time
	Scope                                                 sandbox.Scope
	RequestDigest, ProviderReference, PodUID, ContainerID string
	NodeUID, RuntimeClassUID, Handler                     string
	Artifacts                                             map[string]string
	CRISandboxID                                          string
	QEMUPID                                               int
	QEMUStartTicks                                        uint64
	KVMDescriptor                                         string
	ImageReference, ImageManifest, Architecture           string
	// Containerd can report an OCI index instead of its selected manifest. The
	// trusted publisher resolves that index and binds both digests to this Pod.
	ReportedImageDigest                                     string
	CPUQuota, CPUPeriod, MemoryMax, HardNProc, ScratchBytes int64
	WorkspaceReference                                      string
	// LiveObjects binds policy, storage and namespace observations to exact API
	// revisions. Node and RuntimeClass identity are separately checked below.
	LiveObjects []SubstrateObject
	// Evidence digests identify retained trusted measurement records, not flags.
	NetworkMeasurement, MountMeasurement, ResourceMeasurement string
}

type SubstrateObject struct {
	Resource, Namespace, Name, UID, ResourceVersion string
}

// SubstrateVerifier rereads evidence and API identities on every invocation. It
// never caches a successful observation or grants authority. The evidence
// directory is a trusted AR-only mount, distinct from bootstrap and Workspace.
type SubstrateVerifier struct {
	client dynamic.Interface
	root   *os.Root
	pin    SubstratePin
}

func NewSubstrateVerifier(client dynamic.Interface, directory string, pin SubstratePin) (*SubstrateVerifier, error) {
	if client == nil || !dnsName(pin.Node) || pin.NodeUID == "" ||
		(pin.Architecture != "amd64" && pin.Architecture != "arm64") ||
		!dnsName(pin.RuntimeClass) || pin.RuntimeClassUID == "" || pin.RuntimeHandler == "" ||
		pin.OverheadCPUMillis <= 0 || pin.OverheadMemoryBytes <= 0 || pin.ScratchBytes <= 0 ||
		len(pin.Artifacts) != 6 {
		return nil, sandbox.ErrInvalid
	}
	for _, key := range []string{"qemu", "kernel", "image", "runtime", "configuration", "cni"} {
		if !shaDigest.MatchString(pin.Artifacts[key]) {
			return nil, sandbox.ErrInvalid
		}
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, sandbox.ErrInvalid
	}
	info, err := root.Stat(".")
	if err != nil || info.Mode().Perm()&0077 != 0 || !trustedEvidenceOwner(info) {
		_ = root.Close()
		return nil, sandbox.ErrInvalid
	}
	pin.Artifacts = maps.Clone(pin.Artifacts)
	return &SubstrateVerifier{client: client, root: root, pin: pin}, nil
}

func (v *SubstrateVerifier) Close() error { return v.root.Close() }

func (v *SubstrateVerifier) Verify(ctx context.Context, b sandbox.Binding, pod *v1.Pod) error {
	if pod == nil || pod.UID == "" || pod.Spec.NodeName != v.pin.Node || len(pod.Status.ContainerStatuses) != 1 || pod.Spec.RuntimeClassName == nil || *pod.Spec.RuntimeClassName != v.pin.RuntimeClass {
		return sandbox.ErrIntegrity
	}
	// Kubernetes UIDs are opaque: disallow path components rather than assuming
	// their representation is a UUID.
	name := string(pod.UID)
	if !dnsName(name) {
		return sandbox.ErrIntegrity
	}
	f, err := v.root.OpenFile(name+".json", evidenceOpenFlags, 0)
	if err != nil {
		return sandbox.ErrIntegrity
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || !trustedEvidenceOwner(info) || info.Size() > 32768 {
		return sandbox.ErrIntegrity
	}
	raw, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil || len(raw) > 32768 {
		return sandbox.ErrIntegrity
	}
	var e SubstrateEvidence
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&e) != nil || d.Decode(new(any)) != io.EOF {
		return sandbox.ErrIntegrity
	}
	if v.check(b, pod, e, time.Now()) != nil {
		return sandbox.ErrIntegrity
	}
	var (
		nodeObj, classObj *unstructured.Unstructured
		nodeErr, classErr error
	)
	liveObjs := make([]*unstructured.Unstructured, len(e.LiveObjects))
	liveErrs := make([]error, len(e.LiveObjects))
	var wg sync.WaitGroup
	wg.Add(2 + len(e.LiveObjects))
	go func() {
		defer wg.Done()
		nodeObj, nodeErr = v.client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "nodes"}).Get(ctx, v.pin.Node, metav1.GetOptions{})
	}()
	go func() {
		defer wg.Done()
		classObj, classErr = v.client.Resource(schema.GroupVersionResource{Group: "node.k8s.io", Version: "v1", Resource: "runtimeclasses"}).Get(ctx, *pod.Spec.RuntimeClassName, metav1.GetOptions{})
	}()
	for i, ref := range e.LiveObjects {
		go func(i int, ref SubstrateObject) {
			defer wg.Done()
			group := ""
			if ref.Resource == "networkpolicies" {
				group = "networking.k8s.io"
			}
			liveObjs[i], liveErrs[i] = v.client.Resource(schema.GroupVersionResource{Group: group, Version: "v1", Resource: ref.Resource}).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		}(i, ref)
	}
	wg.Wait()
	var node v1.Node
	if nodeErr != nil || runtime.DefaultUnstructuredConverter.FromUnstructured(nodeObj.Object, &node) != nil || string(node.UID) != v.pin.NodeUID || node.DeletionTimestamp != nil || node.Status.NodeInfo.Architecture != v.pin.Architecture {
		return sandbox.ErrIntegrity
	}
	ready := false
	for _, c := range node.Status.Conditions {
		if c.Type == v1.NodeReady && c.Status == v1.ConditionTrue {
			ready = true
		}
	}
	if !ready {
		return sandbox.ErrIntegrity
	}
	var class nodev1.RuntimeClass
	if classErr != nil || runtime.DefaultUnstructuredConverter.FromUnstructured(classObj.Object, &class) != nil || string(class.UID) != v.pin.RuntimeClassUID || class.DeletionTimestamp != nil || class.Handler != e.Handler {
		return sandbox.ErrIntegrity
	}
	if class.Overhead == nil || class.Overhead.PodFixed.Cpu().MilliValue() != v.pin.OverheadCPUMillis || class.Overhead.PodFixed.Memory().Value() != v.pin.OverheadMemoryBytes {
		return sandbox.ErrIntegrity
	}
	claims := map[string]*v1.PersistentVolumeClaim{}
	volumes := map[string]*v1.PersistentVolume{}
	for i, ref := range e.LiveObjects {
		obj, err := liveObjs[i], liveErrs[i]
		if err != nil || string(obj.GetUID()) != ref.UID || obj.GetResourceVersion() != ref.ResourceVersion || obj.GetDeletionTimestamp() != nil {
			return sandbox.ErrIntegrity
		}
		if ref.Resource == "persistentvolumeclaims" {
			var claim v1.PersistentVolumeClaim
			if runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &claim) != nil || claim.Status.Phase != v1.ClaimBound || claim.Spec.VolumeName == "" {
				return sandbox.ErrIntegrity
			}
			claims[claim.Name] = &claim
		}
		if ref.Resource == "persistentvolumes" {
			var volume v1.PersistentVolume
			if runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &volume) != nil || volume.Status.Phase != v1.VolumeBound {
				return sandbox.ErrIntegrity
			}
			volumes[volume.Name] = &volume
		}
	}
	for _, claim := range claims {
		volume := volumes[claim.Spec.VolumeName]
		if volume == nil || volume.Spec.ClaimRef == nil || volume.Spec.ClaimRef.UID != claim.UID || volume.Spec.ClaimRef.Name != claim.Name || volume.Spec.ClaimRef.Namespace != claim.Namespace {
			return sandbox.ErrIntegrity
		}
	}
	scratch, err := NewScratchVerifier(v.client, func(_ context.Context, _ *v1.Pod, claim *v1.PersistentVolumeClaim, volume *v1.PersistentVolume) error {
		c, p := claims[claim.Name], volumes[volume.Name]
		if c == nil || p == nil || c.UID != claim.UID || p.UID != volume.UID || c.ResourceVersion != claim.ResourceVersion || p.ResourceVersion != volume.ResourceVersion {
			return sandbox.ErrIntegrity
		}
		return nil // Physical backing was observed in this exact fresh receipt.
	})
	if err != nil || scratch(ctx, pod) != nil {
		return sandbox.ErrIntegrity
	}
	if ctx.Err() != nil || !e.ExpiresAt.After(time.Now()) {
		return sandbox.ErrIntegrity
	}
	return nil
}

func (v *SubstrateVerifier) check(b sandbox.Binding, pod *v1.Pod, e SubstrateEvidence, now time.Time) error {
	r := b.Request
	if e.Version != 1 || e.ObservedAt.After(now) || !e.ExpiresAt.After(now) || e.ExpiresAt.Sub(e.ObservedAt) <= 0 || e.ExpiresAt.Sub(e.ObservedAt) > 30*time.Second || e.Scope != r.Scope || e.RequestDigest != r.Operation.Digest || e.ProviderReference == "" || e.ProviderReference != b.ProviderReference || e.PodUID != string(pod.UID) || e.ContainerID == "" || e.ContainerID != pod.Status.ContainerStatuses[0].ContainerID {
		return sandbox.ErrIntegrity
	}
	if e.NodeUID != v.pin.NodeUID || e.RuntimeClassUID != v.pin.RuntimeClassUID || e.Handler != v.pin.RuntimeHandler || !maps.Equal(e.Artifacts, v.pin.Artifacts) || e.CRISandboxID == "" || e.QEMUPID <= 0 || e.QEMUStartTicks == 0 || e.KVMDescriptor != "anon_inode:kvm-vm" {
		return sandbox.ErrIntegrity
	}
	observedImage := pod.Status.ContainerStatuses[0].ImageID
	if _, manifest, ok := strings.Cut(observedImage, "@"); ok {
		observedImage = manifest
	}
	reportedImage := e.ReportedImageDigest
	if reportedImage == "" {
		reportedImage = e.ImageManifest
	} else if !strings.HasSuffix(e.ImageReference, "@"+e.ImageManifest) {
		return sandbox.ErrIntegrity
	}
	if !slices.Contains(r.Profile.Platform.Architectures, v.pin.Architecture) || r.Runtime.Architecture != v.pin.Architecture || e.Architecture != v.pin.Architecture || e.ImageReference != r.Runtime.Image || !shaDigest.MatchString(e.ImageManifest) || !shaDigest.MatchString(reportedImage) || observedImage != reportedImage {
		return sandbox.ErrIntegrity
	}
	if e.CPUPeriod <= 0 || e.CPUQuota <= 0 || e.CPUQuota*1000 != int64(r.Profile.Resources.CPU.Limit)*e.CPUPeriod || e.MemoryMax != r.Profile.Resources.Memory.Limit || e.HardNProc != r.Profile.Resources.MaxProcesses || e.ScratchBytes != v.pin.ScratchBytes || e.WorkspaceReference == "" || e.WorkspaceReference != r.Workspace.Reference {
		return sandbox.ErrIntegrity
	}
	for _, digest := range []string{e.NetworkMeasurement, e.MountMeasurement, e.ResourceMeasurement} {
		if !shaDigest.MatchString(digest) {
			return sandbox.ErrIntegrity
		}
	}
	// Require exact namespace, one policy and all three volume claim/PV pairs.
	counts := map[string]int{}
	seen := map[string]bool{}
	claims := map[string]bool{}
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == "workspace" || volume.Name == "state" {
			if volume.PersistentVolumeClaim == nil {
				return sandbox.ErrIntegrity
			}
			claims[volume.PersistentVolumeClaim.ClaimName] = true
		}
	}
	claims[pod.Name+"-tmp"] = true
	for _, ref := range e.LiveObjects {
		key := ref.Resource + "/" + ref.Namespace + "/" + ref.Name
		if ref.Name == "" || ref.UID == "" || ref.ResourceVersion == "" || seen[key] {
			return sandbox.ErrIntegrity
		}
		seen[key] = true
		switch ref.Resource {
		case "namespaces":
			if ref.Namespace != "" || ref.Name != pod.Namespace {
				return sandbox.ErrIntegrity
			}
		case "networkpolicies":
			if ref.Namespace != pod.Namespace {
				return sandbox.ErrIntegrity
			}
		case "persistentvolumeclaims":
			if ref.Namespace != pod.Namespace || !claims[ref.Name] {
				return sandbox.ErrIntegrity
			}
		case "persistentvolumes":
			if ref.Namespace != "" {
				return sandbox.ErrIntegrity
			}
		default:
			return sandbox.ErrIntegrity
		}
		counts[ref.Resource]++
	}
	if counts["namespaces"] != 1 || counts["networkpolicies"] != 1 || counts["persistentvolumeclaims"] != 3 || counts["persistentvolumes"] != 3 {
		return sandbox.ErrIntegrity
	}
	return nil
}
