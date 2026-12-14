package platform

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"unicode/utf8"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	strictjson "sigs.k8s.io/json"
)

// ReleaseDigest binds the installer's reviewed bytes to the immutable seed
// identities. It is separate from the normalized spec and installed UID digest.
const ReleaseDigest = "traffic.olares.io/release-digest"

func DeliveryDigest(files map[string]string) string {
	h := sha256.New()
	for _, id := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%d:%s:%x\n", len(id), id, sha256.Sum256([]byte(files[id])))
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}

// ValidateDelivery is shared by the installer and the controller. These YAML
// files use the JSON subset so there is exactly one decoding of scalar types.
// No namespace, status, revocation identity or caller-supplied UID is legal.
func ValidateDelivery(files map[string]string) (map[string]string, error) {
	_, digests, err := parseDelivery(files)
	return digests, err
}

func parseDelivery(files map[string]string) (map[string]*unstructured.Unstructured, map[string]string, error) {
	if len(files) < 2 || len(files) > bundle.MaxServices+1 || files["root"] == "" {
		return nil, nil, fmt.Errorf("invalid release inventory")
	}
	parts := map[string]*unstructured.Unstructured{}
	digests := map[string]string{}
	refs := []any{}
	total := 0
	specs := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(files)) {
		raw := files[id]
		total += len(raw)
		if len(raw) > bundle.MaxSpecBytes || total > bundle.MaxBundleBytes || !utf8.ValidString(raw) {
			return nil, nil, fmt.Errorf("invalid delivery at %s (%d bytes, total %d)", id, len(raw), total)
		}
		var obj document
		if warnings, err := strictjson.UnmarshalStrict([]byte(raw), &obj); err != nil || len(warnings) > 0 {
			return nil, nil, fmt.Errorf("invalid or duplicate JSON fields in %s", id)
		}
		spec, _ := obj["spec"].(document)
		kind, name := "ServiceTrafficPolicy", id+"-v1"
		if id == "root" {
			kind, name = "PlatformTrafficPolicy", Name
		}
		expected := policy(kind, name, spec)
		if spec == nil || !reflect.DeepEqual(expected.Object, obj) {
			return nil, nil, fmt.Errorf("invalid release envelope %s", id)
		}
		digest, err := bundle.ServiceDigest(spec)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", id, err)
		}
		parts[id], digests[id] = expected, digest
		if id != "root" {
			refs = append(refs, document{"service": id, "name": name, "digest": digest})
			data, err := json.Marshal(spec)
			if err != nil {
				return nil, nil, err
			}
			specs[id] = string(data)
		}
	}
	selection := document{"defaultDeny": true, "services": refs}
	if !reflect.DeepEqual(objectSpec(parts["root"]), selection) {
		return nil, nil, fmt.Errorf("release index does not match service names, order or digests")
	}
	names, err := selectedNames(selection)
	if err != nil {
		return nil, nil, err
	}
	if len(names) != len(refs) {
		return nil, nil, fmt.Errorf("unrecognized release services")
	}
	get := func(id string) (string, bool) { s, ok := specs[id]; return s, ok }
	limits, err := readBaseline(get)
	if err != nil {
		return nil, nil, err
	}
	if _, err = limits.compileServices(names, get); err != nil {
		return nil, nil, err
	}
	return parts, digests, nil
}
