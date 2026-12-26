package access

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	admission "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Catalog retains revoked references for deterministic cleanup. Only the
// projection's second, live read may contribute an active authorization.
type Catalog struct {
	Sets, Policies, Requests map[string]*unstructured.Unstructured
}

func (r Registry) Catalog(ctx context.Context) (Catalog, error) {
	return r.readCatalog(ctx, true)
}

func (r Registry) systemCatalog(ctx context.Context) (Catalog, error) {
	return r.readCatalog(ctx, false)
}

func (r Registry) readCatalog(ctx context.Context, requests bool) (Catalog, error) {
	read := func(plural string) (map[string]*unstructured.Unstructured, error) {
		list, err := r.resource(plural).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		if list.GetContinue() != "" || list.GetResourceVersion() == "" {
			return nil, fmt.Errorf("partial %s inventory", plural)
		}
		result := map[string]*unstructured.Unstructured{}
		for j := range list.Items {
			o := &list.Items[j]
			if o.GetDeletionTimestamp() != nil || o.GetUID() == "" || o.GetNamespace() != Namespace {
				return nil, fmt.Errorf("unstable %s inventory", plural)
			}
			result[o.GetName()] = o
		}
		return result, nil
	}
	var c Catalog
	var err error
	if c.Sets, err = read("appcapabilitysets"); err != nil {
		return c, err
	}
	if requests {
		if c.Requests, err = read("appaccessrequests"); err != nil {
			return c, err
		}
	}
	c.Policies, err = read("appaccesspolicies")
	return c, err
}

func PolicyMatches(set, policy, request *unstructured.Unstructured) ([]HTTPMatch, error) {
	spec, ok, _ := unstructured.NestedMap(policy.Object, "spec", "system")
	if request != nil {
		if ok || stringAt(policy, "spec", "requestRef") != request.GetName() {
			return nil, fmt.Errorf("ambiguous request")
		}
		spec, _, _ = unstructured.NestedMap(request.Object, "spec")
	}
	names, _, _ := unstructured.NestedStringSlice(spec, "capabilities")
	if len(names) == 0 || spec["targetRef"] != set.GetName() {
		return nil, fmt.Errorf("invalid target reference")
	}
	return resolveCapabilities(set, names)
}

func (c Catalog) Resolve(policy *unstructured.Unstructured) (set, req *unstructured.Unstructured, source SourceSpec) {
	name := stringAt(policy, "spec", "requestRef")
	if name != "" {
		req = c.Requests[name]
		if req == nil || policy.GetName() != "request-"+string(req.GetUID()) {
			return nil, nil, SourceSpec{}
		}
		raw, _, _ := unstructured.NestedStringMap(req.Object, "spec", "source")
		source = sourceSpec(raw)
		return c.Sets[stringAt(req, "spec", "targetRef")], req, source
	}
	if !Published(policy) {
		return nil, nil, SourceSpec{}
	}
	set = c.Sets[stringAt(policy, "spec", "system", "targetRef")]
	if set == nil || stringAt(policy, "status", "publication", "targetUID") != string(set.GetUID()) {
		return nil, nil, SourceSpec{}
	}
	source, err := SystemSource(policy)
	if err != nil {
		return nil, nil, SourceSpec{}
	}
	return set, nil, source
}

func (r Registry) Guarded(ctx context.Context, uid types.UID) (Authority, error) {
	return r.guarded(ctx, uid, true)
}

func (r Registry) guarded(ctx context.Context, uid types.UID, includeEntry bool) (Authority, error) {
	a, digest, err := r.platform(ctx, uid, includeEntry)
	if err != nil {
		return Authority{}, err
	}
	g, err := r.Client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, GuardName, metav1.GetOptions{})
	if err != nil {
		return Authority{}, err
	}
	// Only the optional trailing Envoy SecurityPolicy webhook depends on
	// Entry routes. Still check every core hook, the CA, scope and writer UIDs.
	if n := len(g.Webhooks); !includeEntry && n > 0 && g.Webhooks[n-1].Name == "entry."+Group {
		g.Webhooks = g.Webhooks[:n-1]
	}
	if err = a.checkGuard(g, uid, digest); err != nil {
		if err == ErrGuardDrift {
			a.withdrawOnly = true
			return a, err
		}
		return Authority{}, err
	}
	a.inventory, err = readInventory(g.Annotations[builtinKey])
	if err != nil {
		a.withdrawOnly = true
		return a, ErrGuardDrift
	}
	return a, nil
}

// Only the referenced source is resolved for a request. Network and mesh
// mutations never require a full scan of applications or Pods.
func (r Registry) Admission(ctx context.Context, uid types.UID, req admission.AdmissionRequest) (Authority, error) {
	workload := req.Resource.Group == "" || req.Resource.Group == "apps"
	a, err := r.guarded(ctx, uid, !workload)
	if err == ErrGuardDrift && withdrawal(req) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if req.Resource.Group == Group {
		return a, nil
	}
	f, ok := a.Fences[req.Namespace]
	if !ok || !workload || wizardMutation(req) {
		return a, nil
	}
	c, err := r.Catalog(ctx)
	if err != nil {
		return a, err
	}
	seen := map[types.UID]bool{}
	add := func(w ReservedWorkload) error {
		i := w.Instance
		if seen[i.WorkloadUID] {
			return nil
		}
		seen[i.WorkloadUID] = true
		if w.Creator != "" {
			name := strings.TrimPrefix(w.Creator, "system:serviceaccount:kube-system:")
			sa, err := r.Client.CoreV1().ServiceAccounts("kube-system").Get(ctx, name, metav1.GetOptions{})
			if err != nil || sa.DeletionTimestamp != nil || sa.UID == "" {
				return fmt.Errorf("unavailable workload controller")
			}
			w.CreatorUID = sa.UID
			if name == "replicaset-controller" {
				list, err := r.Client.AppsV1().ReplicaSets(i.Namespace).List(ctx, metav1.ListOptions{})
				if err != nil || list.Continue != "" || list.ResourceVersion == "" {
					return fmt.Errorf("incomplete replica sets")
				}
				for j := range list.Items {
					rs := &list.Items[j]
					if parent := metav1.GetControllerOf(rs); parent != nil && parent.UID == i.WorkloadUID && parent.Kind == "Deployment" && rs.DeletionTimestamp == nil {
						w.ReplicaSets = append(w.ReplicaSets, rs.UID)
					}
				}
			}
		}
		f.Workloads = append(f.Workloads, w)
		return nil
	}
	for _, set := range c.Sets {
		if !Published(set) || a.inactive(set) || stringAt(set, "spec", "target", "namespace") != req.Namespace {
			continue
		}
		t, err := PublishedReceiver(set)
		if err != nil {
			return a, err
		}
		target, err := Target(set)
		if err != nil {
			return a, err
		}
		w, err := r.resolveWorkload(ctx, t.Instance, t.Service, target.Workload)
		if err != nil {
			return a, err
		}
		if w.Instance == t.Instance && maps.Equal(w.Selector, t.Selector) {
			if err = add(w); err != nil {
				return a, err
			}
		} else {
			// Reserve the account while a replaced workload is re-verified and republished.
			f.Workloads = append(f.Workloads, ReservedWorkload{Instance: Instance{Account: t.Account}})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(c.Policies)) {
		set, request, src := c.Resolve(c.Policies[key])
		if set == nil || !Published(set) || a.RetiredBuiltin(set, c.Policies[key]) {
			continue
		}
		w, err := r.ResolveSource(ctx, req.Namespace, f.UID, src)
		if err != nil {
			return a, err
		}
		if w.Instance.complete() && (request != nil || w.Instance.enrolled(c.Policies[key])) {
			w.applicationCaller = request != nil && src.NamespaceType == ""
			if err = add(w); err != nil {
				return a, err
			}
		} else if src.Namespace == req.Namespace || src.NamespaceType == "UserSpace" && strings.HasPrefix(req.Namespace, "user-space-") {
			// Reserve the account during deletion, replacement and cache gaps.
			f.Workloads = append(f.Workloads, ReservedWorkload{Instance: Instance{Account: src.Account}})
		}
	}
	a.Fences[req.Namespace] = f
	return a, nil
}
