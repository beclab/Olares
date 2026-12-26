package projection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/types"
)

// Build a bounded snapshot from the current protected scope. Keep every
// published listener and every route name, even after the last caller
// leaves. This lets revocation proceed without a running source workload.
func discoverFrom(ctx context.Context, r access.Registry, a access.Authority, uid types.UID, c access.Catalog) (Installation, error) {
	i := Installation{Approver: a.Writers[access.Executor]}
	spaces := slices.Sorted(maps.Keys(a.Fences))
	mesh := map[string]*MeshHandoff{}
	for _, ns := range spaces {
		f := a.Fences[ns]
		policies, err := accessNetwork(ns)
		if err != nil {
			return Installation{}, err
		}
		if ns == "os-gateway" && len(a.EntryHosts) > 0 {
			i.EntryHosts = a.EntryHosts
			entry, err := access.EntryIngress(i.EntryHosts)
			if err != nil {
				return Installation{}, err
			}
			policies = append(policies, entry)
		}
		h := Handoff{Name: ns, UID: f.UID, Exclusive: true, Release: string(uid), Digest: Digest(policies)}
		i.Network = append(i.Network, h)
		if f.Mesh {
			mesh[ns] = &MeshHandoff{Handoff: h, EntryRoutes: f.EntryRoutes, withdrawOnly: a.WithdrawOnly()}
		}
	}
	if a.WithdrawOnly() {
		i.bindingErr = access.ErrGuardDrift
	} else {
		i.bindingErr = r.Bind(ctx, a, c)
	}
	targets := map[string]access.Receiver{}
	listeners := map[string]Listener{}
	blocked := map[string]bool{}
	for name, set := range c.Sets {
		if !access.Published(set) {
			continue
		}
		t, err := access.PublishedReceiver(set)
		h := mesh[t.Namespace]
		if err != nil || h == nil || h.UID != t.NamespaceUID {
			return Installation{}, fmt.Errorf("unbound published listener %s", name)
		}
		if err := c.CheckSources(set, t); err != nil {
			blocked[name] = true
			i.bindingErr = errors.Join(i.bindingErr, err)
		}
		l := Listener{Namespace: t.Namespace, Workload: t.WorkloadUID, Port: t.TargetPort, Selector: t.Selector}
		routes, err := access.RetainedRoutes(set)
		if err != nil {
			return Installation{}, err
		}
		h.Routes = append(h.Routes, routes...)
		if l.jwks() {
			return Installation{}, fmt.Errorf("JWKS listener cannot serve HTTP grants")
		}
		h.Listeners = append(h.Listeners, l)
		if t.Namespace == "os-framework" && t.Service == "app-service" && t.Account == access.AppServiceAccount && t.TargetPort == 6755 {
			keys := l
			keys.Port = access.AppServiceJWKSPort
			if !keys.jwks() {
				return Installation{}, fmt.Errorf("unexpected app-service selector")
			}
			h.Listeners = append(h.Listeners, keys)
		}
		targets[name], listeners[name] = t, l
	}
	observed := map[[6]string]access.ReservedWorkload{}
	for _, name := range slices.Sorted(maps.Keys(c.Policies)) {
		policy := c.Policies[name]
		set, req, source := c.Resolve(policy)
		if set == nil || !access.Published(set) {
			continue
		}
		t := targets[set.GetName()]
		h := mesh[t.Namespace]
		g := Registration{Set: set, Policy: policy, Request: req, Target: t}
		// A terminal withdrawal does not depend on an available caller.
		if dependencyField(policy, "spec", "desiredState") == "Revoked" ||
			req != nil && (dependencyField(req, "status", "decision", "outcome") == "Withdrawn" || dependencyField(req, "status", "issuance", "phase") == "Revoked") {
			i.Registrations = append(i.Registrations, g)
			continue
		}
		matches, err := access.PolicyMatches(set, policy, req)
		if err != nil {
			// A removed capability invalidates the entire grant. Keep
			// reconciling so obsolete authorizations are actually deleted.
			i.Registrations = append(i.Registrations, g)
			continue
		}
		// Retain the listener and obsolete route names for revocation, but
		// never project a caller from conflicting published catalogs.
		if blocked[set.GetName()] || a.Replaced(set) || a.Replaced(policy) || a.RetiredBuiltin(set, policy) {
			i.Registrations = append(i.Registrations, g)
			continue
		}
		for _, ns := range spaces {
			key := source.Key(ns)
			if source.Namespace != "" && ns != source.Namespace {
				continue
			}
			w, ok := observed[key]
			if !ok {
				w, err = r.ResolveSource(ctx, ns, a.Fences[ns].UID, source)
				if err != nil {
					return Installation{}, err
				}
				observed[key] = w
			}
			if w.Instance.WorkloadUID == "" {
				continue
			}
			g.Callers = append(g.Callers, Caller{Instance: w.Instance, Selector: w.Selector})
			for _, m := range matches {
				h.Catalog = append(h.Catalog, Grant{Listener: listeners[set.GetName()], Match: m, Namespace: ns, Account: w.Instance.Account})
			}
		}
		i.Registrations = append(i.Registrations, g)
	}
	for _, ns := range spaces {
		h := mesh[ns]
		if h == nil || len(h.Listeners) == 0 {
			continue
		}
		slices.Sort(h.Routes)
		h.Routes = slices.Compact(h.Routes)
		digest, err := h.CatalogDigest()
		if err != nil {
			return Installation{}, err
		}
		h.Digest = digest
		i.Mesh = append(i.Mesh, *h)
	}
	return i, nil
}
