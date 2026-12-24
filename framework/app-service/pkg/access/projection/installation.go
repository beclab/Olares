package projection

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	net "k8s.io/api/networking/v1"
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

// Installation is one fenced set of namespaces with a complete catalog.
// Evidence expires independently of the grants. No new grants may be
// inferred from unreviewed objects found in the cluster.
type Installation struct {
	DaemonNamespaces map[string]bool
	bindingErr       error
	EntryHosts       []string
	Network          []Handoff
	Mesh             []MeshHandoff
	Registrations    []Registration
	Approver         types.UID
	Evidence         access.Evidence
	EvidenceUntil    time.Time
}

func (g Registration) binding(ctx context.Context, r access.Registry, e access.Evidence, approver types.UID, now time.Time) (Binding, error) {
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
	if err != nil || policy == nil {
		return empty, err
	}
	set, err := read("appcapabilitysets", g.Set)
	if err != nil || set == nil {
		return empty, err
	}
	b := Binding{Set: set, Policy: policy, Target: g.Target, Registered: map[types.UID]access.Instance{}}
	if g.Request == nil {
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
		if _, ok := access.ApprovalReference(request, now); !ok {
			return empty, nil
		}
		record, err := access.Issued(request)
		if err != nil || record.Revoked || record.PolicyUID != policy.GetUID() {
			return empty, nil
		}
		app := access.Application{Request: request, Set: set, Source: g.Callers[0].Instance, Target: g.Target}
		if _, err := app.InstanceScope(policy, record, approver, now); err != nil {
			return empty, nil
		}
		b.Approval = &Approval{Request: request, Record: record, Approver: approver}
	}
	for _, c := range g.Callers {
		var ok bool
		if g.Request != nil {
			_, ok, err = c.Instance.ObserveApplication(ctx, r.Client, c.Selector, e, g.Target)
		} else {
			_, ok, err = c.Instance.Observe(ctx, r.Client, c.Selector, e)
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
	endpoints, ok, err := g.Target.Observe(ctx, r.Client, e)
	if err != nil || !ok {
		return empty, err
	}
	if g.Target.Validate(set, endpoints) != nil {
		return empty, nil
	}
	b.Endpoints = endpoints
	return b, nil
}

func (i Installation) desired(ctx context.Context, r access.Registry, now time.Time) (Output, error) {
	spaces := map[string]types.UID{}
	var listeners []Listener
	var bindings []Binding

	if len(i.Network) == 0 || now.IsZero() {
		return Output{}, fmt.Errorf("missing installation scope")
	}
	release := i.Network[0].Release
	for _, h := range i.Network {
		if h.Release == "" || h.Release != release || !h.Exclusive || h.UID == "" || spaces[h.Name] != "" {
			return Output{}, fmt.Errorf("invalid network handoff")
		}
		spaces[h.Name] = h.UID
	}
	seen := map[string]bool{}
	for _, h := range i.Mesh {
		digest, err := h.CatalogDigest()
		if err != nil || digest != h.Digest || seen[h.Name] || !h.Exclusive || h.Release != release || spaces[h.Name] != h.UID || h.UID == "" {
			return Output{}, fmt.Errorf("invalid mesh catalog")
		}
		seen[h.Name] = true
		listeners = append(listeners, h.Listeners...)
	}
	for _, g := range i.Registrations {
		t := g.Target
		if !seen[t.Namespace] || spaces[t.Namespace] != t.NamespaceUID {
			return Output{}, fmt.Errorf("unmanaged receiver")
		}
		for _, c := range g.Callers {
			if spaces[c.Instance.Namespace] == "" || spaces[c.Instance.Namespace] != c.Instance.NamespaceUID {
				return Output{}, fmt.Errorf("unmanaged caller")
			}
		}
		if now.Before(i.EvidenceUntil) {
			b, err := g.binding(ctx, r, i.Evidence, i.Approver, now)
			if err != nil {
				return Output{}, err
			}
			if b.Policy != nil {
				bindings = append(bindings, b)
			}
		}
	}
	var network []net.NetworkPolicy
	var err error
	var entry net.NetworkPolicy
	if len(i.EntryHosts) > 0 {
		entry, err = access.EntryIngress(i.EntryHosts)
		if err != nil || spaces[entry.Namespace] == "" {
			return Output{}, fmt.Errorf("invalid Entry handoff")
		}
		network = append(network, entry)
	}
	for _, h := range i.Network {
		policies, err := accessNetwork(h.Name)
		if err != nil || h.Digest != Digest(append(inNamespace(network, h.Name), policies...)) {
			return Output{}, fmt.Errorf("network catalog differs from handoff")
		}
	}
	out, err := Compile(spaces, listeners, bindings, now)
	if err == nil && entry.Name != "" && now.Before(i.EvidenceUntil) {
		out.Network = append(out.Network, entry)
	}
	return out, err
}

func inNamespace(network []net.NetworkPolicy, name string) []net.NetworkPolicy {
	var out []net.NetworkPolicy
	for _, p := range network {
		if p.Namespace == name {
			out = append(out, p)
		}
	}
	return out
}

// Step converges authorization before touching shared transport. Re-read
// each dependency layer before attaching its authorizations.
func (i Installation) Step(ctx context.Context, r access.Registry, now time.Time) (bool, error) {
	out, err := i.desired(ctx, r, now)
	if err != nil {
		return false, err
	}
	pending := false
	for _, h := range i.Mesh {
		var active []Grant
		for _, g := range out.grants {
			if g.Listener.Namespace == h.Name {
				active = append(active, g)
			}
		}
		ready := make(map[string]bool)
		stable, err := h.reconcile(ctx, r.Client, r.Dynamic, active, ready)
		if err != nil {
			return false, err
		}
		if !stable {
			// A single receiver namespace can publish complete system grants
			// while other routes are still being created. Never infer Blocked
			// or Revoked from an incomplete pass.
			if len(i.Mesh) != 1 || len(ready) == 0 {
				return false, nil
			}
			i.Registrations = out.completed(i.Registrations, ready)
			if len(i.Registrations) == 0 {
				return false, nil
			}
			pending = true
		}
	}
	if errors.Is(i.bindingErr, access.ErrGuardDrift) {
		return false, access.ErrGuardDrift
	}
	// Only the native writer may create the mTLS ingress. Verify its
	// exact live spec before publishing any dependent authorizations.
	if len(i.EntryHosts) > 0 {
		want, err := access.EntryIngress(i.EntryHosts)
		if err != nil {
			return false, err
		}
		var verified bool
		for _, h := range i.Network {
			if h.Name == want.Namespace {
				if err := checkPolicy(ctx, r, want, h.UID, types.UID(h.Release)); err != nil {
					return false, err
				}
				verified = true
			}
		}
		if !verified {
			return false, fmt.Errorf("missing entry gateway handoff")
		}
	}
	for _, h := range i.Network {
		if err := CheckTransport(ctx, r, h.Name, h.UID, types.UID(h.Release)); err != nil {
			return false, err
		}
	}
	stable, err := i.report(ctx, r, out.matched)
	return stable && !pending, err
}

func (out Output) completed(registrations []Registration, ready map[string]bool) []Registration {
	var completed []Registration
	for _, g := range registrations {
		if g.Request != nil || g.Policy == nil {
			continue
		}
		routes := out.routes[g.Policy.GetUID()]
		if len(routes) > 0 && !slices.ContainsFunc(routes, func(name string) bool { return !ready[name] }) {
			completed = append(completed, g)
		}
	}
	return completed
}
