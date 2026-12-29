package projection

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

type Pin struct {
	Kind, Name, Hash string
	UID              types.UID
}

// OwnedDeclaration checks Helm ownership and liveness only. The projector
// still verifies the pinned UID and spec before publishing a binding.
func OwnedDeclaration(o *unstructured.Unstructured, kind string, installation types.UID) bool {
	return installation != "" && access.Current(o, kind) && o.GetGeneration() > 0 &&
		helmOwned(o, "traffic-policy-controller", access.Namespace) && o.GetAnnotations()[access.Installation] == string(installation)
}

// A reviewed declaration cannot be substituted by an object of the same name.
// Revocations may only remove the active grant.
func (p Pin) matches(o *unstructured.Unstructured, installation types.UID) bool {
	if !OwnedDeclaration(o, p.Kind, installation) || o.GetName() != p.Name || o.GetUID() != p.UID {
		return false
	}
	spec, found, err := unstructured.NestedMap(o.Object, "spec")
	if err != nil || !found {
		return false
	}
	if p.Kind == "AppAccessPolicy" && spec["desiredState"] == "Revoked" {
		spec["desiredState"] = "Active"
	}
	raw, err := json.Marshal(spec)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(raw)) == p.Hash
}

// enroll works on a fresh copy per pass. Missing optional components leave
// their listeners denied. No runtime discovery can add to the installer pins.
func (i *Installation) enroll(ctx context.Context, r access.Registry, installation types.UID) error {
	if len(i.Pins) == 0 {
		return nil
	}
	c := access.Catalog{Sets: map[string]*unstructured.Unstructured{}, Policies: map[string]*unstructured.Unstructured{}}
	for _, pin := range i.Pins {
		objects, plural := c.Sets, "appcapabilitysets"
		switch pin.Kind {
		case "AppAccessPolicy":
			objects, plural = c.Policies, "appaccesspolicies"
		case "AppCapabilitySet":
		default:
			return fmt.Errorf("unexpected declaration kind")
		}
		if pin.Name == "" || objects[pin.Name] != nil {
			return fmt.Errorf("invalid declaration pin")
		}
		o, err := r.Read(ctx, plural, pin.Name)
		if err != nil {
			return err
		}
		if o != nil && pin.matches(o, installation) {
			objects[pin.Name] = o
		}
	}
	receivers := map[string]access.Receiver{}
	for name, set := range c.Sets {
		target, err := access.Target(set)
		if err != nil || target.Namespace != i.Namespace {
			continue
		}
		var receiver access.Receiver
		published := access.Published(set)
		if published {
			receiver, err = access.PublishedReceiver(set)
		} else {
			receiver, err = r.Receiver(ctx, set, i.UID)
		}
		// A missing or replaced receiver keeps its deny-only listener. Never
		// discard unrelated verified grants in the same namespace.
		if err != nil || receiver.NamespaceUID != i.UID || !slices.ContainsFunc(i.Listeners, func(l Listener) bool {
			return l.Namespace == receiver.Namespace && l.Workload == receiver.WorkloadUID && l.Port == receiver.TargetPort && maps.Equal(l.Selector, receiver.Selector)
		}) {
			continue
		}
		if !published {
			updated, e := r.PublishSet(ctx, c, set, receiver)
			if e != nil {
				continue
			}
			c.Sets[name] = updated
		}
		receivers[name] = receiver
	}
	workloads := map[[6]string]access.ReservedWorkload{}
	for _, name := range slices.Sorted(maps.Keys(c.Policies)) {
		p := c.Policies[name]
		target := value(p, "spec", "system", "targetRef")
		// Keep the policy for status readback even when its target is unavailable.
		i.Registrations = append(i.Registrations, Registration{Policy: p})
		set := c.Sets[target]
		receiver, ok := receivers[target]
		if !ok {
			continue
		}
		source, err := access.SystemSource(p)
		if err != nil {
			continue
		}
		g := Registration{Set: set, Policy: p, Target: receiver}
		if value(p, "spec", "desiredState") == "Active" {
			var principal access.Instance
			for ns, uid := range i.Sources {
				if uid == "" || source.NamespaceType == "Platform" && ns != source.Namespace || source.NamespaceType == "UserSpace" && !strings.HasPrefix(ns, "user-space-") {
					continue
				}
				key := source.Key(ns)
				w, ok := workloads[key]
				if !ok {
					w, err = r.ResolveSource(ctx, ns, uid, source)
					if err != nil {
						continue
					}
					workloads[key] = w
				}
				if w.Instance.WorkloadUID == "" {
					continue
				}
				principal = w.Instance
				g.Callers = append(g.Callers, Caller{Instance: w.Instance, Selector: w.Selector})
			}
			if source.NamespaceType != "Platform" || len(g.Callers) == 1 {
				g.Policy, err = r.PublishSystem(ctx, set, p, principal)
				if err != nil {
					continue
				}
			}
		}
		i.Registrations[len(i.Registrations)-1] = g
	}
	return nil
}
