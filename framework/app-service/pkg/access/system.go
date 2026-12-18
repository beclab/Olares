package access

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Instance identifies one installed workload, not an individual replica.
// The registry and live observation must be obtained independently.
type Instance struct {
	Namespace, NamespaceType, Application, Account, Owner  string
	NamespaceUID, InstallationUID, WorkloadUID, AccountUID types.UID
}

func (i Instance) complete() bool {
	return i.Namespace != "" && i.Application != "" && i.Account != "" && i.Owner != "" &&
		i.NamespaceUID != "" && i.InstallationUID != "" && i.WorkloadUID != "" && i.AccountUID != ""
}

// SystemRelease is the bound snapshot checked against a second live read.
type SystemRelease struct {
	Set, Policy *unstructured.Unstructured
}

// ObservedBindings validates the projection report shared by the installer and
// runtime checks. A current NoVerifiedBinding report has no callers. Consumers
// must still match a live identity before granting access.
func (r SystemRelease) ObservedBindings(now time.Time) (map[string]string, bool) {
	p := r.Policy
	if now.IsZero() || !Current(r.Set, setKind) || !Current(p, policyKind) || !Published(r.Set) || !Published(p) ||
		stringAt(p, "spec", "desiredState") != "Active" || stringAt(p, "spec", "system", "targetRef") != r.Set.GetName() ||
		stringAt(p, "status", "publication", "targetUID") != string(r.Set.GetUID()) {
		return nil, false
	}
	gen, _, _ := unstructured.NestedInt64(p.Object, "status", "observedGeneration")
	count, found, err := unstructured.NestedInt64(p.Object, "status", "matchedInstances")
	if gen <= 0 || gen != p.GetGeneration() || !found || err != nil {
		return nil, false
	}
	ids, present, err := unstructured.NestedStringMap(p.Object, "status", "identities")
	if err != nil || count != int64(len(ids)) {
		return nil, false
	}
	phase := stringAt(p, "status", "phase")
	if count == 0 {
		return nil, !present && phase == "Blocked" && stringAt(p, "status", "reason") == "NoVerifiedBinding"
	}
	until, err := time.Parse(time.RFC3339, stringAt(p, "status", "validUntil"))
	if err != nil || !now.Before(until) || phase != "Applied" {
		return nil, false
	}
	if stringAt(p, "spec", "system", "source", "namespaceType") == "Platform" {
		ns := stringAt(p, "spec", "system", "source", "namespace")
		if count != 1 || ids[ns] == "" || ids[ns] != stringAt(p, "status", "publication", "sourceDigest") {
			return nil, false
		}
	}
	return ids, true
}

// Recreated objects require fresh enrollment even if the spec is identical.
func sameObject(live, pinned *unstructured.Unstructured, kind string) bool {
	return Current(live, kind) && Current(pinned, kind) && live.GetName() == pinned.GetName() &&
		live.GetUID() == pinned.GetUID()
}

// SystemScope resolves a reviewed system policy against complete snapshots.
// This is a candidate scope only. The receiver, endpoints, mesh coverage
// and user proof must be checked separately before enabling traffic.
func (r SystemRelease) SystemScope(set, policy *unstructured.Unstructured, registered map[types.UID]Instance, live []Instance) ([]HTTPMatch, []Instance, error) {
	if !sameObject(set, r.Set, "AppCapabilitySet") || !sameObject(policy, r.Policy, "AppAccessPolicy") {
		return nil, nil, fmt.Errorf("unrecognized system release")
	}
	state, _, _ := unstructured.NestedString(policy.Object, "spec", "desiredState")
	if state == "Revoked" {
		return nil, nil, nil
	}
	if !reflect.DeepEqual(policy.Object["spec"], r.Policy.Object["spec"]) || !SameSpec(set, r.Set) {
		return nil, nil, fmt.Errorf("scope differs from reviewed release")
	}
	if state != "Active" {
		return nil, nil, fmt.Errorf("inactive or mismatched system policy")
	}
	source, _, _ := unstructured.NestedStringMap(policy.Object, "spec", "system", "source")
	routes, err := systemMatches(set, policy)
	if err != nil {
		return nil, nil, err
	}
	var callers []Instance
	for _, i := range live {
		if !i.complete() || registered[i.InstallationUID] != i {
			continue
		}
		valid := i.NamespaceType == "UserSpace" && i.Namespace == "user-space-"+i.Owner
		if i.NamespaceType == "Platform" {
			valid = i.Owner == "platform" && i.Namespace == source["namespace"] && i.Digest() == stringAt(policy, "status", "publication", "sourceDigest")
		}
		if valid && i.NamespaceType == source["namespaceType"] &&
			i.Application == source["application"] && i.Account == source["serviceAccount"] {
			callers = append(callers, i)
		}
	}
	slices.SortFunc(callers, func(a, b Instance) int { return cmp.Compare(a.InstallationUID, b.InstallationUID) })
	if len(callers) == 0 {
		return nil, nil, nil
	}
	return routes, slices.Compact(callers), nil
}

func systemMatches(set, policy *unstructured.Unstructured) ([]HTTPMatch, error) {
	system, _, _ := unstructured.NestedMap(policy.Object, "spec", "system")
	source, _, _ := unstructured.NestedStringMap(system, "source")
	names, _, _ := unstructured.NestedStringSlice(system, "capabilities")
	if system["targetRef"] != set.GetName() || source["application"] == "" || source["serviceAccount"] == "" || source["serviceAccount"] == "default" {
		return nil, fmt.Errorf("invalid system scope")
	}
	rule := sourceRule{application: source["application"], account: source["serviceAccount"]}
	switch {
	case source["namespaceType"] == "UserSpace" && len(source) == 3:
		rule.kind = "SystemApp"
	case source["namespaceType"] == "Platform" && len(source) == 4 && platformIdentity(source["namespace"], rule.application, rule.account):
		rule.kind, rule.namespace = "Platform", source["namespace"]
	default:
		return nil, fmt.Errorf("invalid system source")
	}
	return resolveFor(set, names, &rule)
}

func capabilityIndex(set *unstructured.Unstructured) (map[string]capability, error) {
	defs, ok, err := unstructured.NestedFieldNoCopy(set.Object, "spec", "capabilities")
	entries, valid := defs.([]any)
	if err != nil || !ok || !valid || len(entries) == 0 {
		return nil, fmt.Errorf("missing capability list")
	}
	index := make(map[string]capability, len(entries))
	for _, v := range entries {
		def, _ := v.(map[string]any)
		name, _ := def["name"].(string)
		if _, found := index[name]; found || name == "" {
			return nil, fmt.Errorf("ambiguous capability name")
		}
		m, err := parseMatch(def)
		if err != nil {
			return nil, fmt.Errorf("invalid capability %q: %w", name, err)
		}
		sources, err := allowedSources(def)
		if err != nil {
			return nil, fmt.Errorf("invalid capability %q: %w", name, err)
		}
		index[name] = capability{match: m, sources: sources}
	}
	return index, nil
}

// Route inventory must also include withdrawn grants so the reconciler can
// remove their old mesh resources. This function never authorizes a caller.
func resolveCapabilities(set *unstructured.Unstructured, names []string) ([]HTTPMatch, error) {
	return resolveFor(set, names, nil)
}

func resolveFor(set *unstructured.Unstructured, names []string, source *sourceRule) ([]HTTPMatch, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("missing capability list")
	}
	index, err := capabilityIndex(set)
	if err != nil {
		return nil, err
	}
	routes := make([]HTTPMatch, 0, len(names))
	for _, name := range names {
		m, found := index[name]
		if !found {
			return nil, fmt.Errorf("unknown or repeated capability %q", name)
		}
		if source != nil && !m.allows(*source) {
			return nil, fmt.Errorf("%w %q", ErrSourceNotAllowed, name)
		}
		routes = append(routes, m.match)
		delete(index, name)
	}
	return routes, nil
}

// SameSpec accepts only the API server's Exact default on capability sets.
// Other differences, including unknown fields, must remain visible.
func SameSpec(a, b *unstructured.Unstructured) bool {
	if a == nil || b == nil || a.GetKind() != b.GetKind() {
		return false
	}
	if reflect.DeepEqual(a.Object["spec"], b.Object["spec"]) {
		return true
	}
	return a.GetKind() == "AppCapabilitySet" && reflect.DeepEqual(defaultedSpec(a), defaultedSpec(b))
}

func defaultedSpec(set *unstructured.Unstructured) any {
	spec := set.DeepCopy().Object["spec"]
	obj, _ := spec.(map[string]any)
	caps, _ := obj["capabilities"].([]any)
	for _, raw := range caps {
		if c, ok := raw.(map[string]any); ok && c != nil {
			if _, present := c["pathType"]; !present {
				c["pathType"] = "Exact"
			}
		}
	}
	return spec
}
