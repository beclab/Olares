package routecontrol

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	gateway "github.com/beclab/Olares/framework/app-service/pkg/gateway"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/json"
)

func entryAccepted(o *unstructured.Unstructured, section string) bool {
	if o.GetGeneration() <= 0 || o.GetDeletionTimestamp() != nil {
		return false
	}
	policy := o.GetKind() != "HTTPRoute"
	field, ref := "parents", "parentRef"
	if policy {
		field, ref = "ancestors", "ancestorRef"
	}
	parents, _, _ := unstructured.NestedSlice(o.Object, "status", field)
	for _, raw := range parents {
		item, _ := raw.(map[string]any)
		parent, _, _ := unstructured.NestedMap(item, ref)
		ns := parent["namespace"]
		if ns == nil {
			ns = o.GetNamespace()
		}
		if item["controllerName"] != "gateway.envoyproxy.io/gatewayclass-controller" || ns != defaultGatewayNS || parent["name"] != defaultGatewayName ||
			(parent["kind"] != nil && parent["kind"] != "Gateway") || (parent["group"] != nil && parent["group"] != gatewayGVK.Group) ||
			(parent["sectionName"] != section && (!policy || parent["sectionName"] != nil)) {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(item, "conditions")
		if entryConditions(conditions, o.GetGeneration(), "Accepted") && (policy || entryConditions(conditions, o.GetGeneration(), "ResolvedRefs")) {
			return true
		}
	}
	return false
}

func entryConditions(conditions []any, generation int64, key string) bool {
	for _, item := range conditions {
		c, _ := item.(map[string]any)
		if c["type"] == key {
			return generation > 0 && c["observedGeneration"] == generation && c["status"] == "True"
		}
	}
	return false
}

// Never adopt a namesake, even if it has all expected labels. Every change
// invalidates status until the gateway observes the new generation.
func syncEntry(ctx context.Context, c client.Client, desired *unstructured.Unstructured, section string, remove bool) (bool, error) {
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(desired.GroupVersionKind())
	err := c.Get(ctx, client.ObjectKeyFromObject(desired), current)
	if apierrors.IsNotFound(err) {
		if remove {
			return true, nil
		}
		return false, c.Create(ctx, desired.DeepCopy())
	}
	if err != nil {
		return false, err
	}
	owner, want := metav1.GetControllerOf(current), metav1.GetControllerOf(desired)
	if owner == nil || want == nil || owner.UID == "" || owner.UID != want.UID || current.GetLabels()[entryLabel] != string(want.UID) ||
		owner.Name != want.Name || owner.Kind != want.Kind || owner.APIVersion != want.APIVersion {
		return false, fmt.Errorf("foreign Entry object")
	}
	if current.GetDeletionTimestamp() != nil {
		return false, nil
	}
	if remove {
		uid, rv := current.GetUID(), current.GetResourceVersion()
		if uid == "" || rv == "" {
			return false, fmt.Errorf("unversioned Entry object")
		}
		return false, client.IgnoreNotFound(c.Delete(ctx, current, client.Preconditions{UID: &uid, ResourceVersion: &rv}))
	}
	if !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]) {
		current.Object["spec"] = desired.Object["spec"]
		return false, c.Update(ctx, current)
	}
	return entryAccepted(current, section), nil
}

// The receiver grants access. The route writer only verifies that grant and
// cannot silently adopt a replacement or a broader namespace authorization.
func verifyEntryGrant(ctx context.Context, c client.Reader, namespace string, uid types.UID) error {
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	key := client.ObjectKey{Namespace: authNamespace, Name: "entry-auth-" + namespace}
	if err := c.Get(ctx, key, grant); err != nil {
		return err
	}
	want := entryGrantSpec(namespace)
	if uid == "" || grant.GetUID() != uid || grant.GetDeletionTimestamp() != nil || !reflect.DeepEqual(grant.Object["spec"], want) {
		return fmt.Errorf("unbound Entry verification grant")
	}
	return nil
}

func entryDependencies(ctx context.Context, c client.Reader, r *srr.SharedRouteRegistry, pin types.UID) (entryPlan, error) {
	var control core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control); err != nil {
		return entryPlan{}, err
	}
	if pin == "" || control.UID != pin || control.DeletionTimestamp != nil || r.UID == "" {
		return entryPlan{}, fmt.Errorf("invalid Entry enrollment")
	}
	// The receiver owns the grant. Scope each enrollment to one SRR UID.
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: authNamespace, Name: "entry-auth-" + r.Namespace}, grant); err != nil {
		return entryPlan{}, err
	}
	var b EntryBinding
	data := grant.GetAnnotations()[access.Group+"/"+string(r.UID)]
	if issues, e := json.UnmarshalStrict([]byte(data), &b); e != nil || len(issues) > 0 || grant.GetDeletionTimestamp() != nil || grant.GetUID() == "" || b.GrantUID != grant.GetUID() || grant.GetAnnotations()[access.InstallationKey] != string(pin) {
		return entryPlan{}, fmt.Errorf("invalid Entry enrollment")
	}
	if _, system := systems[r.Name]; !system && (grant.GetAnnotations()[entryOwnerKey] == "" || b.Registry != r.Name || b.Backend.Controller == "" || !routeNetworkReady(ctx, c, r)) {
		return entryPlan{}, fmt.Errorf("unverified application Entry")
	}
	plan, err := b.compileWithGrants(r, func(name string) (access.SystemRelease, error) { return access.ReadGatewayRelease(ctx, c, pin, name) })
	if err != nil {
		return entryPlan{}, err
	}
	if shared, sharedErr := sharedViewerPlan(ctx, c, r, b); sharedErr != nil {
		return entryPlan{}, sharedErr
	} else if shared.business != nil {
		plan = shared
	}
	owner, err := entryOwner(ctx, c, b.Owner)
	if err != nil || owner.OwnerUID != b.OwnerUID || owner.CreatorUID != b.CreatorUID || owner.Zone != b.Zone {
		return entryPlan{}, fmt.Errorf("unbound Entry owner")
	}
	var ns core.Namespace
	if err = c.Get(ctx, client.ObjectKey{Name: r.Namespace}, &ns); err != nil {
		return entryPlan{}, err
	}
	if ns.Labels[entryNamespaceLabel] != "true" || ns.UID != b.NamespaceUID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive {
		return entryPlan{}, fmt.Errorf("unbound Entry namespace")
	}
	if _, system := systems[r.Name]; !system {
		if _, err := checkReceiverGrant(grant, &ns, owner, pin, entryGrantSpec(ns.Name)); err != nil {
			return entryPlan{}, err
		}
		if err := checkedTransport(ctx, c, &ns, pin); err != nil {
			return entryPlan{}, err
		}
	}
	var registries srr.SharedRouteRegistryList
	if err = c.List(ctx, &registries); err != nil {
		return entryPlan{}, err
	}
	if registries.Continue != "" {
		return entryPlan{}, fmt.Errorf("incomplete Entry inventory")
	}
	for _, other := range registries.Items {
		if other.UID == r.UID || other.Spec.RouteMode == srr.RouteModeDirect {
			continue
		}
		for _, host := range other.Spec.HostPatterns {
			host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
			if slices.ContainsFunc(r.Spec.HostPatterns, func(h string) bool {
				return h == host || host == "*" || strings.HasPrefix(host, "*.") && strings.HasSuffix(h, host[1:])
			}) {
				return entryPlan{}, fmt.Errorf("ambiguous Entry authority")
			}
		}
	}
	service := func(namespace, name string, uid types.UID, port int32) error {
		if ownerPin := grant.GetAnnotations()[entryOwnerKey]; ownerPin != "" {
			var actual types.UID
			var err error
			if namespace == r.Namespace {
				live := b
				actual, err = routeReceiver(ctx, c, r, &ns, &live)
				if !reflect.DeepEqual(live.Backend, b.Backend) {
					return fmt.Errorf("changed Entry backend")
				}
				if err == nil && b.Backend.Controller != "" {
					err = b.Backend.Listener.Ready(ctx, c, pin)
				}
			} else {
				actual, err = receiverUID(ctx, c, namespace, name, port)
			}
			_, fixed := systems[r.Name]
			if err != nil || actual != uid || ownerPin != string(b.OwnerUID) || ns.Labels["bytetrade.io/ns-owner"] != b.Owner || fixed && ns.Labels["bytetrade.io/ns-type"] != "user-space" {
				return fmt.Errorf("unbound system receiver")
			}
			return nil
		}
		var svc core.Service
		if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &svc); err != nil {
			return err
		}
		if svc.UID != uid || svc.DeletionTimestamp != nil || svc.Spec.Type == core.ServiceTypeExternalName || len(svc.Spec.Selector) == 0 ||
			!slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool { return p.Port == port && p.Protocol == core.ProtocolTCP }) {
			return fmt.Errorf("unbound Entry service")
		}
		return nil
	}
	if err = service(r.Namespace, r.Spec.Upstream.ServiceName, b.ServiceUID, r.Spec.Upstream.Port); err != nil {
		return entryPlan{}, err
	}
	if plan.auth != nil {
		if err = verifyEntryGrant(ctx, c, r.Namespace, b.GrantUID); err != nil {
			return entryPlan{}, err
		}
		if err = service(authNamespace, authBackend, b.AuthUID, 9091); err != nil {
			return entryPlan{}, err
		}
	}
	if r.Name == "sys-settings" {
		if err := b.verifySettings(ctx, c, &ns, pin); err != nil {
			return entryPlan{}, err
		}
	}
	if r.Name == "sys-market" {
		market := new(unstructured.Unstructured)
		market.SetGroupVersionKind(referenceGrantGVK)
		if err := c.Get(ctx, client.ObjectKey{Namespace: authNamespace, Name: "entry-market-" + ns.Name}, market); err != nil {
			return entryPlan{}, err
		}
		g, e := checkReceiverGrant(market, &ns, owner, pin, marketGrantSpec(ns.Name))
		if e != nil || g.GetUID() != b.MarketGrantUID {
			return entryPlan{}, fmt.Errorf("unbound Market grant")
		}
		if id, e := receiverUID(ctx, c, authNamespace, marketBackend, 81); e != nil || id != b.MarketUID {
			return entryPlan{}, fmt.Errorf("unbound Market backend")
		}
		if id, e := receiverUID(ctx, c, r.Namespace, "market-open", 3010); e != nil || id != b.LaunchUID {
			return entryPlan{}, fmt.Errorf("unbound Market launcher")
		}
	}
	if err = entryGatewayReady(ctx, c, plan.auth != nil); err != nil {
		return entryPlan{}, err
	}
	return plan, nil
}

func withdrawEntry(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry) error {
	// Observe removal of the business route before detaching its protection.
	if err := withdrawNamedEntry(ctx, c, r, r.Name, r.Name+"-l4-authz", r.Name+"-entry-auth"); err != nil {
		return err
	}
	return withdrawLabeledViewerEntries(ctx, c, r, nil)
}

func withdrawNamedEntry(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, business, auth, policy string) error {
	for _, key := range []struct{ kind, name string }{{"HTTPRoute", business}, {"HTTPRoute", auth}, {"SecurityPolicy", policy}} {
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(gatewayGVK.GroupVersion().WithKind(key.kind))
		if key.kind == "SecurityPolicy" {
			o.SetGroupVersionKind(securityPolicyGVK)
		}
		o.SetNamespace(r.Namespace)
		o.SetName(key.name)
		setOwnerSRR(o, r)
		done, err := syncEntry(ctx, c, o, "", true)
		if err != nil || !done {
			return err
		}
	}
	if r.Name == "sys-headscale" {
		if err := syncHeadscaleUpgrade(ctx, c, r, nil, true); err != nil {
			klog.Errorf("entry: withdraw Headscale upgrade policy failed: %v", err)
			return err
		}
	}
	return nil
}

func syncHeadscaleUpgrade(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, desired *unstructured.Unstructured, remove bool) error {
	if desired == nil {
		desired = &unstructured.Unstructured{}
		desired.SetGroupVersionKind(backendTrafficPolicyGVK)
		desired.SetName(r.Name + "-upgrade")
		desired.SetNamespace(r.Namespace)
		setOwnerSRR(desired, r)
	}
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(backendTrafficPolicyGVK)
	err := c.Get(ctx, client.ObjectKeyFromObject(desired), current)
	if apierrors.IsNotFound(err) {
		if remove {
			return nil
		}
		return c.Create(ctx, desired.DeepCopy())
	}
	if err != nil {
		return err
	}
	owner, want := metav1.GetControllerOf(current), metav1.GetControllerOf(desired)
	if owner == nil || want == nil || owner.UID == "" || owner.UID != want.UID || current.GetLabels()[entryLabel] != string(want.UID) ||
		owner.Name != want.Name || owner.Kind != want.Kind || owner.APIVersion != want.APIVersion {
		return fmt.Errorf("foreign Entry object")
	}
	if current.GetDeletionTimestamp() != nil {
		return nil
	}
	if remove {
		uid, rv := current.GetUID(), current.GetResourceVersion()
		if uid == "" || rv == "" {
			return fmt.Errorf("unversioned Entry object")
		}
		return client.IgnoreNotFound(c.Delete(ctx, current, client.Preconditions{UID: &uid, ResourceVersion: &rv}))
	}
	if !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]) {
		current.Object["spec"] = desired.Object["spec"]
		return c.Update(ctx, current)
	}
	return nil
}

func withdrawLabeledViewerEntries(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, keep map[string]struct{}) error {
	for _, gvk := range []struct {
		kind string
		gvk  schema.GroupVersionKind
	}{
		{"HTTPRoute", gatewayGVK.GroupVersion().WithKind("HTTPRoute")},
		{"SecurityPolicy", securityPolicyGVK},
	} {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.gvk.GroupVersion().WithKind(gvk.kind + "List"))
		if err := c.List(ctx, list, client.InNamespace(r.Namespace), client.MatchingLabels{entryLabel: string(r.UID)}); err != nil {
			return err
		}
		for i := range list.Items {
			item := &list.Items[i]
			if keep != nil {
				if _, ok := keep[item.GetName()]; ok {
					continue
				}
			}
			if item.GetName() == r.Name || item.GetName() == r.Name+"-l4-authz" || item.GetName() == r.Name+"-entry-auth" {
				if keep == nil {
					// Full withdraw already removed the owner objects.
					continue
				}
			}
			setOwnerSRR(item, r)
			done, err := syncEntry(ctx, c, item, "", true)
			if err != nil || !done {
				return err
			}
		}
	}
	return nil
}

func sharedViewerPlan(ctx context.Context, c client.Reader, r *srr.SharedRouteRegistry, b EntryBinding) (entryPlan, error) {
	if _, system := systems[r.Name]; system {
		return entryPlan{}, nil
	}
	var ns core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: r.Namespace}, &ns); err != nil {
		return entryPlan{}, err
	}
	i, err := installedApp(ctx, c, &ns)
	if err != nil || !appcfg.IsShared(&i.app) {
		return entryPlan{}, err
	}
	index := -1
	for n, e := range i.app.Spec.Entrances {
		if gateway.ResourceNameForEntranceApp(strings.ToLower(i.app.Spec.Appid), e.Name) == r.Name {
			index = n
			break
		}
	}
	if index < 0 {
		return entryPlan{}, fmt.Errorf("missing application entrance")
	}
	viewers, err := gateway.ListViewerTenants(ctx, c)
	if err != nil {
		klog.Errorf("gateway: list viewers failed: %v", err)
		return entryPlan{}, err
	}
	union, routes, err := gateway.SharedViewerAuthorities(&i.app, index, viewers)
	if err != nil {
		return entryPlan{}, err
	}
	if !gateway.HostSetsEqual(union, r.Spec.HostPatterns) {
		return entryPlan{}, fmt.Errorf("unregistered entrance host")
	}
	owner := r.Annotations["gateway.olares.io/extauth-user"]
	var plan entryPlan
	foundOwner := false
	for _, route := range routes {
		if len(route.Hosts) == 0 {
			continue
		}
		business, auth, policy := viewerRouteNames(r.Name, route.Viewer.Name, owner)
		compiled := compileViewerRoute(r, route.Viewer.Name, route.Hosts, business, auth, policy)
		if route.Viewer.Name == owner {
			plan = compiled
			foundOwner = true
			continue
		}
		plan.extra = append(plan.extra, compiled)
	}
	if !foundOwner {
		return entryPlan{}, fmt.Errorf("missing application owner viewer")
	}
	_ = b
	return plan, nil
}

func desiredEntryNames(p entryPlan) map[string]struct{} {
	keep := map[string]struct{}{}
	for _, set := range p.sets() {
		if set.business != nil {
			keep[set.business.GetName()] = struct{}{}
		}
		if set.auth != nil {
			keep[set.auth.GetName()] = struct{}{}
		}
		if set.policy != nil {
			keep[set.policy.GetName()] = struct{}{}
		}
	}
	return keep
}

func syncEntrySet(ctx context.Context, c client.Client, obs *entryObservation, p entryPlan, pending ReconcileResult) (ReconcileResult, error) {
	if p.auth != nil {
		auth, authErr := syncEntry(ctx, obs, p.auth, authSection, false)
		if retry := obs.retry(authErr); retry != nil {
			return ReconcileResult{Status: metav1.ConditionUnknown}, retry
		}
		policy, policyErr := syncEntry(ctx, obs, p.policy, businessSection, false)
		if retry := obs.retry(policyErr); retry != nil {
			return ReconcileResult{Status: metav1.ConditionUnknown}, retry
		}
		if !auth || !policy {
			rules, _, _ := unstructured.NestedSlice(p.business.Object, "spec", "rules")
			for _, raw := range rules {
				delete(raw.(map[string]any), "backendRefs")
			}
			if err := unstructured.SetNestedSlice(p.business.Object, rules, "spec", "rules"); err != nil {
				return pending, err
			}
			if _, err := syncEntry(ctx, c, p.business, businessSection, false); err != nil {
				return pending, err
			}
			if authErr != nil {
				return pending, authErr
			}
			return pending, policyErr
		}
	}
	if ready, err := syncEntry(ctx, c, p.business, businessSection, false); !ready || err != nil {
		return pending, err
	}
	return ReconcileResult{}, nil
}

func reconcileEntry(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, pin types.UID) (ReconcileResult, error) {
	pending := ReconcileResult{Status: metav1.ConditionFalse, Reason: "AwaitingDataPlane", Message: "Entry dependencies are not ready"}
	obs := observeEntry(c)
	p, err := entryDependencies(ctx, obs, r, pin)
	if obs.err != nil {
		return ReconcileResult{Status: metav1.ConditionUnknown}, obs.err
	}
	if err != nil {
		if cleanup := withdrawEntry(ctx, c, r); cleanup != nil {
			return pending, cleanup
		}
		return pending, err
	}
	for _, set := range p.sets() {
		if res, err := syncEntrySet(ctx, c, obs, set, pending); err != nil || res.Status != "" {
			return res, err
		}
	}
	if p.upgrade != nil {
		if err := syncHeadscaleUpgrade(ctx, c, r, p.upgrade, false); err != nil {
			klog.Errorf("entry: sync Headscale upgrade policy failed: %v", err)
			return pending, err
		}
	}
	if err := withdrawLabeledViewerEntries(ctx, c, r, desiredEntryNames(p)); err != nil {
		return pending, err
	}
	reason := ReasonReconciled
	if r.Name == "sys-desktop" {
		reason = desktopReady
	}
	return ReconcileResult{Status: metav1.ConditionTrue, Reason: reason, Message: "Entry references accepted", HTTPRouteName: r.Name}, nil
}

func entryGrantSpec(namespace string) map[string]any {
	return map[string]any{
		"from": []any{
			map[string]any{"group": gatewayGVK.Group, "kind": "HTTPRoute", "namespace": namespace},
			map[string]any{"group": securityPolicyGVK.Group, "kind": "SecurityPolicy", "namespace": namespace},
		},
		"to": []any{map[string]any{"group": "", "kind": "Service", "name": authBackend}},
	}
}
