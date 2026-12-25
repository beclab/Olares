package access

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Bind resolves admitted specs and refreshes published bindings after a
// workload replacement once the new workload passes all identity checks.
// Per-object failures must not delay revocation of unrelated grants.
func (r Registry) Bind(ctx context.Context, a Authority, c Catalog) error {
	var failures []error
	pin := func(plural string, objects map[string]*unstructured.Unstructured, o *unstructured.Unstructured, value map[string]any) {
		value["uid"] = string(o.GetUID())
		saved, err := r.status(ctx, plural, o, "publication", value)
		if err != nil {
			failures = append(failures, err)
			return
		}
		if !sameObject(saved, o, o.GetKind()) || !Published(saved) {
			failures = append(failures, fmt.Errorf("publication lost for %s/%s", plural, o.GetName()))
			return
		}
		objects[o.GetName()] = saved
	}
	for _, set := range c.Sets {
		if !Current(set, "AppCapabilitySet") || a.inactive(set) {
			continue
		}
		ns := stringAt(set, "spec", "target", "namespace")
		f := a.Fences[ns]
		if !f.Mesh {
			continue
		}
		target, err := r.Receiver(ctx, set, f.UID)
		if err != nil {
			if publishedUID(set) == "" {
				failures = append(failures, err)
			}
			continue
		}
		if publishedUID(set) != "" {
			if current, err := PublishedReceiver(set); err == nil && reflect.DeepEqual(current, target) {
				continue
			}
		}
		if err = c.CheckSources(set, target); err != nil {
			failures = append(failures, err)
			continue
		}
		pin("appcapabilitysets", c.Sets, set, map[string]any{"receiver": target.Pin()})
	}
	// Persist deletion keys before accepting a change to a published set.
	// On an older CRD the status write fails closed for revisions only.
	for name, set := range c.Sets {
		if !Published(set) || !declared(set) || a.inactive(set) || set.GetGeneration() < 1 {
			continue
		}
		history, pending, err := routeHistory(set)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if pending {
			saved, err := r.status(ctx, "appcapabilitysets", set, "routeHistory", history)
			if err != nil {
				failures = append(failures, err)
			} else if !sameObject(saved, set, setKind) || !SameSpec(saved, set) || !Published(saved) {
				failures = append(failures, fmt.Errorf("lost route inventory for %s", name))
			} else {
				c.Sets[name] = saved
			}
		}
	}
	for _, policy := range c.Policies {
		if !Current(policy, "AppAccessPolicy") || a.inactive(policy) || stringAt(policy, "spec", "desiredState") != "Active" {
			continue
		}
		ref := stringAt(policy, "spec", "system", "targetRef")
		set := c.Sets[ref]
		if ref == "" || !Published(set) || a.inactive(set) {
			continue
		}
		if _, err := systemMatches(set, policy); err != nil {
			failures = append(failures, err)
			continue
		}
		publication := map[string]any{"targetUID": string(set.GetUID())}
		digest, err := a.sourceDigest(ctx, r, policy)
		if err != nil {
			if publishedUID(policy) == "" {
				failures = append(failures, err)
			}
			continue
		}
		if digest != "" {
			publication["sourceDigest"] = digest
		}
		if publishedUID(policy) != "" {
			if stringAt(policy, "status", "publication", "targetUID") == string(set.GetUID()) &&
				stringAt(policy, "status", "publication", "sourceDigest") == digest {
				continue
			}
		}
		pin("appaccesspolicies", c.Policies, policy, publication)
	}
	return errors.Join(failures...)
}
