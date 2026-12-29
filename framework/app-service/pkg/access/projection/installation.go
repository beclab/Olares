package projection

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Registration contains only installation-pinned inputs. Live objects,
// endpoint observations and issuance records are never read from it.
type Registration struct {
	Set, Policy, Request *unstructured.Unstructured
	Target               access.Receiver
	Callers              []Caller
}

// Installation only contains enrollment data from the protected registry.
type Installation struct {
	projection    string
	ready         map[types.UID]bool
	Namespace     string
	UID           types.UID
	Listeners     []Listener
	Registrations []Registration
	// Snapshots from the scoped declaration informers, valid for this pass only.
	Pins    []*unstructured.Unstructured
	Sources map[string]types.UID
}

func (g Registration) binding(ctx context.Context, r access.Registry, installation, approver types.UID) (Binding, error) {
	var empty Binding
	if !access.Current(g.Set, "AppCapabilitySet") || !access.Current(g.Policy, "AppAccessPolicy") {
		return empty, fmt.Errorf("incomplete installation binding")
	}
	read := func(plural string, pin *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		live, err := r.Read(ctx, plural, pin.GetName())
		if err != nil || live == nil {
			return nil, err
		}
		if !access.Current(live, pin.GetKind()) || live.GetUID() != pin.GetUID() || live.GetGeneration() != pin.GetGeneration() || !access.SameSpec(live, pin) {
			return nil, nil
		}
		return live, nil
	}
	policy, err := read("appaccesspolicies", g.Policy)
	if err != nil || policy == nil || value(policy, "spec", "desiredState") == "Revoked" {
		return empty, err
	}
	set, err := read("appcapabilitysets", g.Set)
	if err != nil || set == nil {
		return empty, err
	}
	b := Binding{Set: set, Policy: policy, Target: g.Target, Registered: map[types.UID]access.Instance{}}
	if g.Request == nil {
		if !access.Published(policy) || value(policy, "status", "publication", "targetUID") != string(set.GetUID()) {
			return empty, nil
		}
		b.Release = &access.SystemRelease{Set: g.Set, Policy: g.Policy}
	} else {
		if len(g.Callers) == 0 {
			return empty, nil
		}
		if !access.Current(g.Request, "AppAccessRequest") || len(g.Callers) != 1 {
			return empty, fmt.Errorf("invalid registered request")
		}
		request, err := read("appaccessrequests", g.Request)
		if err != nil || request == nil {
			return empty, err
		}
		if _, ok := access.ApprovalReference(request); !ok {
			return empty, nil
		}
		record, err := access.Issued(request)
		if err != nil || record.Revoked || record.PolicyUID != policy.GetUID() {
			return empty, nil
		}
		app, err := r.ResolveApplication(ctx, request, installation)
		if err != nil || app.Source != g.Callers[0].Instance {
			return empty, err
		}
		if _, err := app.InstanceScope(policy, record, approver); err != nil {
			return empty, nil
		}
		b.Approval = &Approval{Request: request, Record: record, Approver: approver, OwnerUID: app.OwnerUID, ManagerUID: app.ManagerUID}
	}
	for _, c := range g.Callers {
		var ok bool
		if g.Request != nil && c.Instance.NamespaceType == "" {
			_, ok, err = c.Instance.ObserveApplication(ctx, r.Client, c.Selector, nil, g.Target)
		} else {
			_, ok, err = c.Instance.Observe(ctx, r.Client, c.Selector, nil)
		}
		if err != nil {
			return empty, err
		}
		if ok {
			b.Registered[c.Instance.InstallationUID] = c.Instance
			b.Callers = append(b.Callers, c)
		}
	}
	if len(b.Callers) == 0 {
		return empty, nil
	}
	endpoints, ok, err := g.Target.Observe(ctx, r.Client, nil)
	if err != nil || !ok {
		return empty, err
	}
	if g.Target.Validate(set, endpoints) != nil {
		return empty, nil
	}
	b.Endpoints = endpoints
	return b, nil
}

func value(obj *unstructured.Unstructured, path ...string) string {
	v, _, _ := unstructured.NestedString(obj.Object, path...)
	return v
}

func (i Installation) desired(ctx context.Context, r access.Registry, installation, executor types.UID) (Output, error) {
	if i.Namespace == "" || i.UID == "" {
		return Output{}, fmt.Errorf("missing mesh inventory")
	}
	spaces := map[string]types.UID{i.Namespace: i.UID}
	var bindings []Binding
	for _, l := range i.Listeners {
		if l.Namespace != i.Namespace {
			return Output{}, fmt.Errorf("foreign listener")
		}
	}
	for _, g := range i.Registrations {
		if g.Set == nil && g.Policy != nil && g.Request == nil && len(g.Callers) == 0 {
			continue // Blocked system policy, retained only for status.
		}
		if g.Target.Namespace != i.Namespace || g.Target.NamespaceUID != i.UID {
			return Output{}, fmt.Errorf("foreign target")
		}
		for _, c := range g.Callers {
			if uid, known := spaces[c.Instance.Namespace]; known && uid != c.Instance.NamespaceUID {
				return Output{}, fmt.Errorf("inconsistent caller")
			}
			spaces[c.Instance.Namespace] = c.Instance.NamespaceUID
		}
		b, err := g.binding(ctx, r, installation, executor)
		if err != nil {
			return Output{}, err
		}
		if b.Policy != nil {
			bindings = append(bindings, b)
		}
	}
	return Compile(spaces, i.Listeners, bindings)
}
