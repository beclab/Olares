package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/json"
)

var ServiceResource = schema.GroupVersionResource{Group: Resource.Group, Version: Resource.Version, Resource: "servicetrafficpolicies"}
var ChangeResource = schema.GroupVersionResource{Group: Resource.Group, Version: Resource.Version, Resource: "platformtrafficchanges"}

type document = map[string]any

func grouped(k string) bool {
	switch k {
	case "listeners", "ingressManifests", "meshManifests", "frameworkHTTP", "transportServices", "receiverHTTP":
		return true
	}
	return false
}

// These are the mandatory schema sections. Routes, group ownership and
// extension boundaries come from the enrolled CRs, never the binary.
func serviceNames() []string {
	return []string{"app-service", "auth", "bfl", "files", "hami", "headscale", "integration", "market", "monitoring", "platform", "secrets", "tapr", "vault", "wizard"}
}

// Only non-reversible fingerprints survive enrollment. They cannot generate
// even a single grant. This lets a reviewed repair replace a lost v1 CR without
// having to resurrect its original privileges or retaining a second catalog.
type baseline map[string]bool
type serviceReader func(string) (string, bool)

func fingerprint(fields ...any) string {
	raw, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Clear mutable operation lists, retaining group ownership, listener profiles,
// extension scopes and every non-delegated field in the service fingerprint.
func fixedSpec(id string, spec document, index baseline) (string, error) {
	fields, _ := spec["rules"].(document)
	if len(spec) != 2 || spec["service"] != id || len(fields) == 0 {
		return "", fmt.Errorf("invalid receiver %s", id)
	}
	fixed := maps.Clone(fields)
	for _, family := range []string{"receiverHTTP", "frameworkHTTP"} {
		raw, found := fields[family]
		if !found {
			continue
		}
		groups, _ := raw.(document)
		if len(groups) == 0 {
			return "", fmt.Errorf("invalid %s on %s", family, id)
		}
		fixed[family] = slices.Sorted(maps.Keys(groups))
		for group, row := range groups {
			ops, _ := row.([]any)
			if ops == nil || len(ops) > 64 {
				return "", fmt.Errorf("invalid operations for %s/%s", id, group)
			}
			if index == nil {
				continue
			}
			for _, item := range ops {
				op, _ := item.(document)
				if op == nil {
					return "", fmt.Errorf("invalid operation on %s/%s", id, group)
				}
				index[fingerprint("operation", id, family, group, op)] = true
				if family == "frameworkHTTP" {
					index[fingerprint("reserved", id, family, group, str(op, "path"))] = true
				}
			}
		}
	}
	return fingerprint("fixed", id, fixed), nil
}

func readBaseline(get serviceReader) (baseline, error) {
	limits := baseline{}
	for _, id := range serviceNames() {
		raw, ok := get(id)
		var spec document
		if !ok || json.Unmarshal([]byte(raw), &spec) != nil {
			return nil, fmt.Errorf("missing initial receiver %s", id)
		}
		hash, err := fixedSpec(id, spec, limits)
		if err != nil {
			return nil, err
		}
		limits[hash] = true
	}
	if limits[""] || len(limits) > maxFingerprints {
		return nil, fmt.Errorf("invalid or oversized initial permission index")
	}
	return limits, nil
}

func (limits baseline) collect(service string, spec, merged document, extensions document) error {
	hash, err := fixedSpec(service, spec, nil)
	if err != nil {
		return err
	}
	if hash == "" || !limits[hash] {
		return fmt.Errorf("unapproved profile on %s", service)
	}
	for k, v := range spec["rules"].(document) {
		if !grouped(k) {
			if _, exists := merged[k]; exists {
				return fmt.Errorf("duplicate field %s", k)
			}
			merged[k] = v
			continue
		}
		rows, _ := v.(document)
		if len(rows) == 0 {
			return fmt.Errorf("empty group %s/%s", service, k)
		}
		if merged[k] == nil {
			merged[k] = document{}
		}
		dest := merged[k].(document)
		for name, row := range rows {
			if _, exists := dest[name]; exists || row == nil {
				return fmt.Errorf("invalid owner of %s/%s", k, name)
			}
			if k == "receiverHTTP" || k == "frameworkHTTP" {
				if err := limits.validateOperations(service, k, name, row, str(extensions, name)); err != nil {
					return err
				}
			}
			dest[name] = row
		}
	}
	return nil
}

func (limits baseline) compileServices(names []string, get serviceReader) (*rules.Revision, error) {
	// Read extension scopes only from the verified platform section.
	var platform document
	raw, ok := get("platform")
	if !ok || json.Unmarshal([]byte(raw), &platform) != nil {
		return nil, fmt.Errorf("missing platform profile")
	}
	hash, err := fixedSpec("platform", platform, nil)
	if err != nil || !limits[hash] {
		return nil, fmt.Errorf("unapproved platform profile")
	}
	extensions, _ := platform["rules"].(document)["readExtensions"].(document)
	merged := document{}
	extra := map[string]document{}
	for _, id := range names {
		raw, ok := get(id)
		if !ok {
			return nil, fmt.Errorf("missing receiver %s", id)
		}
		var spec document
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			return nil, err
		}
		if businessID(id) {
			extra[id] = spec
			continue
		}
		if err := limits.collect(id, spec, merged, extensions); err != nil {
			return nil, err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(extra)) {
		if err := addBusiness(id, extra[id], merged); err != nil {
			return nil, err
		}
	}
	if merged["receiverHTTP"] == nil {
		return nil, fmt.Errorf("missing receiver inventory")
	}
	rev, _, err := Compile(&unstructured.Unstructured{Object: document{"spec": merged}})
	return rev, err
}

func policy(kind, name string, spec document) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: document{"apiVersion": Resource.GroupVersion().String(), "kind": kind, "metadata": document{"name": name}, "spec": spec}}
}
