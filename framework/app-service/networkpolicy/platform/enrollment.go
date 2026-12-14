package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	SeedPrefix      = "olares-platform-traffic-seed-"
	SeedKey         = "policy.yaml"
	Pins            = "traffic.olares.io/delivery"
	Binding         = "traffic.olares.io/bootstrap-uid"
	FirstDigest     = "traffic.olares.io/initial-digest"
	BootstrapMarker = marker
	RequiredEnv     = "OLARES_TRAFFIC_BUNDLE"
)

type liveReader struct{ dc dynamic.Interface }

func (r liveReader) Root(ctx context.Context) (*unstructured.Unstructured, error) {
	return r.dc.Resource(Resource).Get(ctx, Name, meta.GetOptions{})
}
func (r liveReader) Service(ctx context.Context, name string) (*unstructured.Unstructured, error) {
	return r.dc.Resource(ServiceResource).Get(ctx, name, meta.GetOptions{})
}

func SeedPins(record *core.ConfigMap) (map[string]types.UID, error) {
	var pins map[string]types.UID
	if err := json.Unmarshal([]byte(record.Annotations[Pins]), &pins); err != nil {
		return nil, fmt.Errorf("missing delivery identities")
	}
	names := serviceNames()
	if len(pins) > bundle.MaxServices+1 {
		return nil, fmt.Errorf("too many release services")
	}
	for id := range pins {
		if businessID(id) {
			names = append(names, id)
		}
	}
	if len(pins) != len(names)+1 {
		return nil, fmt.Errorf("invalid number of delivery identities")
	}
	seen := map[types.UID]bool{}
	for _, id := range append(names, "root") {
		if pins[id] == "" || seen[pins[id]] {
			return nil, fmt.Errorf("invalid delivery identity %s", id)
		}
		seen[pins[id]] = true
	}
	return pins, nil
}

func CheckSeed(cm *core.ConfigMap, id, raw string) error {
	if cm.UID == "" || cm.Name != SeedPrefix+id || cm.Namespace != "kube-system" || cm.Immutable == nil || !*cm.Immutable ||
		cm.DeletionTimestamp != nil || len(cm.OwnerReferences) != 0 || len(cm.Finalizers) != 0 ||
		cm.Labels["app.kubernetes.io/managed-by"] != controller || len(cm.Data) != 1 || len(cm.BinaryData) != 0 || cm.Data[SeedKey] != raw {
		return fmt.Errorf("untrusted release document %s", id)
	}
	return nil
}

// Validate every document before the first CR write. Neither an unreferenced
// candidate nor a same-name replacement may be adopted on an install retry.
func readDelivery(ctx context.Context, kube kubernetes.Interface, record *core.ConfigMap) (map[string]*unstructured.Unstructured, error) {
	pins, err := SeedPins(record)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	total := 0
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		cm, err := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, SeedPrefix+id, meta.GetOptions{})
		if err != nil {
			return nil, err
		}
		if cm.UID != pins[id] {
			return nil, fmt.Errorf("replaced release document %s", id)
		}
		raw := cm.Data[SeedKey]
		total += len(raw)
		if len(raw) > bundle.MaxSpecBytes || total > bundle.MaxBundleBytes {
			return nil, fmt.Errorf("release size exceeded at %s", id)
		}
		if err = CheckSeed(cm, id, raw); err != nil {
			return nil, err
		}
		files[id] = raw
	}
	if record.Annotations[ReleaseDigest] != DeliveryDigest(files) {
		return nil, fmt.Errorf("staged traffic release changed")
	}
	parts, _, err := parseDelivery(files)
	if err != nil {
		return nil, err
	}
	for _, o := range parts {
		o.SetAnnotations(map[string]string{Binding: string(record.UID)})
	}
	return parts, nil
}

func createOrVerify(ctx context.Context, api dynamic.ResourceInterface, want *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	o, err := api.Get(ctx, want.GetName(), meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = api.Create(ctx, want, meta.CreateOptions{})
		if err == nil || apierrors.IsAlreadyExists(err) {
			o, err = api.Get(ctx, want.GetName(), meta.GetOptions{})
		}
	}
	if err != nil {
		return nil, err
	}
	if o.GetUID() == "" || o.GetGeneration() != 1 || o.GetDeletionTimestamp() != nil || len(o.GetOwnerReferences()) != 0 || len(o.GetFinalizers()) != 0 ||
		o.GetAnnotations()[Binding] != want.GetAnnotations()[Binding] || o.GetAnnotations()[Publisher] != "" ||
		o.GroupVersionKind() != want.GroupVersionKind() || !reflect.DeepEqual(o.Object["spec"], want.Object["spec"]) {
		return nil, fmt.Errorf("cannot adopt %s %s", want.GetKind(), want.GetName())
	}
	return o, nil
}

func enroll(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, cm *core.ConfigMap) (*unstructured.Unstructured, error) {
	if cm.UID == "" || len(cm.OwnerReferences) != 0 {
		return nil, fmt.Errorf("missing installation identity")
	}
	if cm.Annotations[marker] != "pending" {
		root, err := (liveReader{dc}).Root(ctx)
		if err != nil {
			return nil, err
		}
		if err = checkRecord(cm, root); err != nil {
			return nil, err
		}
		return root, nil
	}
	parts, err := readDelivery(ctx, kube, cm)
	if err != nil {
		return nil, err
	}
	proof, err := permissionIndex(parts)
	if err != nil {
		return nil, err
	}
	root := parts["root"]
	spec := root.Object["spec"].(document)
	for _, raw := range spec["services"].([]any) {
		ref := raw.(document)
		part, err := createOrVerify(ctx, dc.Resource(ServiceResource), parts[ref["service"].(string)])
		if err != nil {
			return nil, err
		}
		ref["uid"] = string(part.GetUID())
	}
	digest, err := bundle.RootDigest(spec)
	if err != nil {
		return nil, err
	}
	o, err := createOrVerify(ctx, dc.Resource(Resource), root)
	if err != nil {
		return nil, err
	}
	cm.Annotations[marker] = string(o.GetUID())
	cm.Annotations[FirstDigest] = digest
	cm.Annotations[PermissionIndex] = proof
	if _, _, err = resolve(ctx, dc, cm, o); err != nil {
		return nil, err
	}
	if _, err = kube.CoreV1().ConfigMaps(cm.Namespace).Update(ctx, cm, meta.UpdateOptions{}); err != nil {
		return nil, err
	}
	return o, nil
}

func checkRecord(cm *core.ConfigMap, o *unstructured.Unstructured) error {
	if cm.UID == "" || cm.DeletionTimestamp != nil || len(cm.OwnerReferences) != 0 || cm.Labels["app.kubernetes.io/managed-by"] != controller ||
		o.GetUID() == "" || o.GetGeneration() < 1 || o.GetDeletionTimestamp() != nil || len(o.GetOwnerReferences()) != 0 ||
		cm.Annotations[marker] != string(o.GetUID()) || o.GetAnnotations()[Binding] != string(cm.UID) || !strings.HasPrefix(cm.Annotations[FirstDigest], "sha256:") {
		return fmt.Errorf("unbound traffic policy")
	}
	_, err := SeedPins(cm)
	return err
}

func resolve(ctx context.Context, dc dynamic.Interface, cm *core.ConfigMap, o *unstructured.Unstructured) (*rules.Revision, string, error) {
	if err := checkRecord(cm, o); err != nil {
		return nil, "", err
	}
	names, err := selectedNames(objectSpec(o))
	if err != nil {
		return nil, "", err
	}
	digest := cm.Annotations[FirstDigest]
	if o.GetGeneration() != 1 {
		digest, err = approvedDigest(ctx, dc, o)
		if err != nil {
			return nil, "", err
		}
	}
	sel := bundle.Selection{Version: bundle.Version{Installation: cm.UID, Root: o.GetUID(), Generation: o.GetGeneration(), Digest: digest}, Services: names}
	snapshot, err := bundle.Resolve(ctx, liveReader{dc}, sel)
	if err != nil {
		return nil, "", err
	}
	var limits baseline
	if o.GetGeneration() == 1 {
		// Resolve proved this exact selection matches FirstDigest.
		limits, err = readBaseline(snapshot.Service)
		if err == nil {
			installed, e := installedBaseline(cm)
			if e != nil || !maps.Equal(limits, installed) {
				return nil, "", fmt.Errorf("permission fingerprints do not match initial selection")
			}
		}
	} else {
		limits, err = installedBaseline(cm)
	}
	if err != nil {
		return nil, "", err
	}
	rev, err := limits.compileServices(sel.Services, snapshot.Service)
	if err != nil {
		return nil, "", err
	}
	return rev.Bind(Epoch(o, digest)), digest, nil
}

// The enrollment record is write-once under the admission guard. The index
// is bounded independently of the payload (under 202 KiB of annotations).
const PermissionIndex = "traffic.olares.io/permission-index"
const maxFingerprints = 3000

func permissionIndex(parts map[string]*unstructured.Unstructured) (string, error) {
	index, err := readBaseline(func(id string) (string, bool) {
		if parts[id] == nil {
			return "", false
		}
		raw, err := json.Marshal(objectSpec(parts[id]))
		return string(raw), err == nil
	})
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(slices.Sorted(maps.Keys(index)))
	return string(raw), err
}

func installedBaseline(cm *core.ConfigMap) (baseline, error) {
	var keys []string
	if json.Unmarshal([]byte(cm.Annotations[PermissionIndex]), &keys) != nil || len(keys) < len(serviceNames()) || len(keys) > maxFingerprints {
		return nil, fmt.Errorf("invalid installation permission index")
	}
	limits := baseline{}
	for _, key := range keys {
		if len(key) != 64 || limits[key] {
			return nil, fmt.Errorf("invalid installation fingerprint")
		}
		limits[key] = true
	}
	return limits, nil
}
