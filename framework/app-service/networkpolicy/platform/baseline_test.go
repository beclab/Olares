package platform

import (
	"encoding/json"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/testfixture"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"maps"
	"slices"
)

// Delivery reconstructs the frozen comparison baseline for legacy fixtures.
// Fresh installs must supply a verified Wizard release.
func Delivery() (map[string]string, error) {
	parts, err := reviewed()
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(parts))
	result := map[string]string{}
	refs := []any{}
	total := 0
	add := func(id string, o *unstructured.Unstructured) error {
		b, err := o.MarshalJSON()
		if err != nil {
			return err
		}
		total += len(b)
		if len(b) > bundle.MaxSpecBytes || total > bundle.MaxBundleBytes {
			return fmt.Errorf("delivery exceeds budget at %s (%d bytes, total %d)", id, len(b), total)
		}
		result[id] = string(b)
		return nil
	}
	for _, id := range names {
		spec := runtime.DeepCopyJSON(parts[id])
		digest, err := bundle.ServiceDigest(spec)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", id, err)
		}
		name := id + "-v1"
		refs = append(refs, document{"service": id, "name": name, "digest": digest})
		if err = add(id, policy("ServiceTrafficPolicy", name, spec)); err != nil {
			return nil, err
		}
	}
	if len(refs) == 0 || len(refs) > bundle.MaxServices {
		return nil, fmt.Errorf("invalid release service count")
	}
	if err = add("root", policy("PlatformTrafficPolicy", Name, document{"defaultDeny": true, "services": refs})); err != nil {
		return nil, err
	}
	return result, nil
}

func reviewed() (map[string]document, error) { return testfixture.Parts() }

func fixtureLimits() baseline {
	parts, err := reviewed()
	if err != nil {
		panic(err)
	}
	limits, err := readBaseline(func(id string) (string, bool) {
		raw, e := json.Marshal(parts[id])
		return string(raw), e == nil
	})
	if err != nil {
		panic(err)
	}
	return limits
}

func Seed() (*unstructured.Unstructured, error) {
	parts, err := reviewed()
	if err != nil {
		return nil, err
	}
	merged := document{}
	limits := fixtureLimits()
	for id, s := range parts {
		if err := limits.collect(id, s, merged, nil); err != nil {
			return nil, err
		}
	}
	return policy("PlatformTrafficPolicy", Name, merged), nil
}
