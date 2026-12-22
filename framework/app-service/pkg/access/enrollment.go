package access

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Bind resolves only admitted, unbound specs. The status subresource uses
// the resourceVersion from the snapshot. Never rebind a published UID.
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
		if publishedUID(set) != "" || !Current(set, "AppCapabilitySet") || a.inactive(set) {
			continue
		}
		ns := stringAt(set, "spec", "target", "namespace")
		f := a.Fences[ns]
		if !f.Mesh {
			continue
		}
		target, err := r.Receiver(ctx, set, f.UID)
		if err != nil {
			failures = append(failures, err)
			continue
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
		if publishedUID(policy) != "" || !Current(policy, "AppAccessPolicy") || a.inactive(policy) || stringAt(policy, "spec", "desiredState") != "Active" {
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
			failures = append(failures, err)
			continue
		}
		if digest != "" {
			publication["sourceDigest"] = digest
		}
		pin("appaccesspolicies", c.Policies, policy, publication)
	}
	return errors.Join(failures...)
}
