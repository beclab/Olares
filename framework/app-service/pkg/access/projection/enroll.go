package projection

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Admission reserves system declarations for the installer. Never accept
// request-derived grants or unowned objects from the same namespace.
func ownedDeclaration(o *unstructured.Unstructured, kind string, installation types.UID) bool {
	if installation == "" || !access.Current(o, kind) || o.GetGeneration() <= 0 {
		return false
	}
	// VerifyExecutor pins the enclosing namespace on each reconciliation.
	// If an earlier release also pinned the object, it must still agree.
	pin, pinned := o.GetAnnotations()[access.Installation]
	if kind == "AppCapabilitySet" && access.Standalone(o) {
		return !pinned || pin == string(installation)
	}
	return (!pinned || pin == string(installation)) && helmOwned(o, "os-framework", "os-framework") &&
		(kind == "AppCapabilitySet" || kind == "AppAccessPolicy" && value(o, "spec", "system", "targetRef") != "" && value(o, "spec", "requestRef") == "")
}

// The informer nominates candidates only. Verify live ownership and the
// same generation before resolving receivers or publishing any grant.
func sameDeclaration(pin, live *unstructured.Unstructured, installation types.UID) bool {
	return ownedDeclaration(live, pin.GetKind(), installation) && live.GetName() == pin.GetName() &&
		live.GetUID() == pin.GetUID() && live.GetGeneration() == pin.GetGeneration() && access.SameSpec(live, pin)
}

func (i *Installation) enroll(ctx context.Context, r access.Registry, installation types.UID) error {
	if len(i.Pins) == 0 && len(i.overlays) == 0 {
		return nil
	}
	c := access.Catalog{Sets: map[string]*unstructured.Unstructured{}, Policies: map[string]*unstructured.Unstructured{}}
	for _, pin := range i.Pins {
		objects, plural := c.Sets, "appcapabilitysets"
		switch pin.GetKind() {
		case "AppAccessPolicy":
			objects, plural = c.Policies, "appaccesspolicies"
		case "AppCapabilitySet":
		default:
			return fmt.Errorf("unexpected declaration kind")
		}
		if pin.GetName() == "" || objects[pin.GetName()] != nil {
			return fmt.Errorf("invalid declaration pin")
		}
		o, err := r.Read(ctx, plural, pin.GetName())
		if err != nil {
			return err
		}
		if sameDeclaration(pin, o, installation) {
			objects[pin.GetName()] = o
		}
	}
	receivers := map[string]access.Receiver{}
	i.receivers = map[types.UID]bool{}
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
			if access.RetryableAPIError(err) {
				return err
			}
		}
		if access.Standalone(set) {
			var tpl core.PodTemplateSpec
			l, e := inspectListener(ctx, r.Client, i.Namespace, set, &tpl)
			if e == nil && published {
				var live access.Receiver
				live, e = r.Receiver(ctx, set, i.UID)
				if e == nil && (live.AccountUID != receiver.AccountUID || live.ServiceUID != receiver.ServiceUID || live.WorkloadUID != receiver.WorkloadUID) {
					e = fmt.Errorf("receiver replaced")
				}
			}
			if e == nil && err == nil && receiver.WorkloadUID == l.Workload && receiver.NamespaceUID == i.UID && receiver.TargetPort == l.Port && maps.Equal(receiver.Selector, l.Selector) {
				if e = c.CheckSources(set, receiver); e == nil {
					e = i.protect(l, tpl)
				}
			} else if e == nil {
				e = fmt.Errorf("invalid receiver")
			}
			if access.RetryableAPIError(e) {
				return e
			}
			if e != nil {
				i.pending = true
				continue
			}
			if !published && !access.GuardedReceiver(&tpl.ObjectMeta, &tpl.Spec) {
				// Publication triggers the proxy rollout. Wait until the original
				// gateway and health probe grants have been read back.
				i.publishAfterApply = append(i.publishAfterApply, func(ctx context.Context) error {
					_, err := r.PublishSet(ctx, c, set, receiver)
					return err
				})
				continue
			}
		}
		// A missing or replaced receiver keeps its deny-only listener. Never
		// discard unrelated verified grants in the same namespace.
		if err != nil || receiver.NamespaceUID != i.UID || !access.Standalone(set) && !slices.ContainsFunc(i.Listeners, func(l Listener) bool {
			return l.Namespace == receiver.Namespace && l.Workload == receiver.WorkloadUID && l.Port == receiver.TargetPort && maps.Equal(l.Selector, receiver.Selector)
		}) {
			continue
		}
		if !published {
			updated, e := r.PublishSet(ctx, c, set, receiver)
			if access.RetryableAPIError(e) {
				return e
			}
			if e != nil {
				continue
			}
			c.Sets[name] = updated
		}
		receivers[name] = receiver
		i.receivers[set.GetUID()] = true
		probes, err := receiverProbes(ctx, r, target, receiver)
		if err != nil {
			return err
		}
		i.probes = append(i.probes, probes...)
	}
	i.overlayListeners()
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
				if source.NamespaceType == "UserSpace" && i.owner != "" && ns != "user-space-"+i.owner {
					continue
				}
				key := source.Key(ns)
				w, ok := workloads[key]
				if !ok {
					w, err = r.ResolveSource(ctx, ns, uid, source)
					if access.RetryableAPIError(err) {
						return err
					}
					if err != nil {
						continue
					}
					workloads[key] = w
				}
				if w.Instance.WorkloadUID == "" {
					continue
				}
				principal = w.Instance
				caller := Caller{Instance: w.Instance, Selector: w.Selector}
				if tenant := i.tenants[ns]; tenant.UID == uid {
					caller.role = tenant.Role
				}
				g.Callers = append(g.Callers, caller)
			}
			if source.NamespaceType != "Platform" || len(g.Callers) == 1 {
				g.Policy, err = r.PublishSystem(ctx, set, p, principal)
				if access.RetryableAPIError(err) {
					return err
				}
				if err != nil {
					continue
				}
			}
		}
		i.Registrations[len(i.Registrations)-1] = g
	}
	return nil
}
