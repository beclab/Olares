package controllers

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	marketNamespace = "os-framework"
	marketServer    = "market-backend"
	marketTenantKey = security.MarketTenantLabel
	marketMeshLabel = "traffic.olares.io/market-backend-mtls"
	marketPolicyAPI = "policy.linkerd.io/v1alpha1"
)

var marketServerGVK = schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"}

// MarketTenantReconciler enrolls activated tenants when the Market mesh
// Server exists. The framework release continues to own the listener,
// Chart reader and the pre-existing static tenant policies.
type MarketTenantReconciler struct {
	DirectAuth bool
	Client     client.Client
	Reader     client.Reader
}

func (r *MarketTenantReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Client, r.Reader = mgr.GetClient(), mgr.GetAPIReader()
	return ctrl.NewControllerManagedBy(mgr).Named("market-tenant").For(&iamv1alpha2.User{}).Complete(r)
}

func (r *MarketTenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	tenant := req.Name
	if len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 {
		return ctrl.Result{}, nil
	}
	var user iamv1alpha2.User
	err := r.Client.Get(ctx, req.NamespacedName, &user)
	if err != nil {
		// The tenant's runtime policies are garbage-collected with the User,
		// including when deletion happened while the controller was offline.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if err := r.pruneMarketCatalog(ctx, &user); err != nil {
		return ctrl.Result{}, err
	}
	active := user.DeletionTimestamp.IsZero() && activeusers.IsActivated(&user)
	if !active {
		return ctrl.Result{}, errors.Join(r.reconcileTenant(ctx, &user, false), r.reconcileMarketLifecycle(ctx, &user, false))
	}

	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(marketServerGVK)
	if err := r.Reader.Get(ctx, client.ObjectKey{Namespace: marketNamespace, Name: marketServer}, server); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{RequeueAfter: 2 * time.Minute}, r.reconcileMarketLifecycle(ctx, &user, false)
		}
		if meta.IsNoMatchError(err) {
			return ctrl.Result{RequeueAfter: 2 * time.Minute}, nil
		}
		return ctrl.Result{}, err
	}
	if server.GetUID() == "" || server.GetDeletionTimestamp() != nil {
		return ctrl.Result{RequeueAfter: 2 * time.Minute}, r.reconcileMarketLifecycle(ctx, &user, false)
	}
	selector, _, _ := unstructured.NestedStringMap(server.Object, "spec", "podSelector", "matchLabels")
	access, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
	port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
	protocol, _, _ := unstructured.NestedString(server.Object, "spec", "proxyProtocol")
	if selector["app"] != "appstore" || selector[marketMeshLabel] != "required" || access != "deny" || port != 8080 || protocol != "HTTP/1" {
		return ctrl.Result{}, errors.Join(fmt.Errorf("Market Server does not match the strict backend contract"), r.reconcileMarketLifecycle(ctx, &user, false))
	}
	return ctrl.Result{RequeueAfter: 2 * time.Minute}, errors.Join(r.reconcileTenant(ctx, &user, true), r.reconcileMarketLifecycle(ctx, &user, true))
}

// Catalog groups can disappear while a tenant stays active. Kubernetes GC
// handles user removal, while this pass withdraws grants removed from the CR.
func (r *MarketTenantReconciler) pruneMarketCatalog(ctx context.Context, user *iamv1alpha2.User) error {
	wanted := map[client.ObjectKey]map[string]bool{}
	objects := append(marketTenantGrants(user.Name, r.DirectAuth), marketLifecycleResources(user.Name)...)
	objects = append(objects, marketProgressRoute(user.Name))
	for _, o := range objects {
		k := client.ObjectKeyFromObject(o)
		if wanted[k] == nil {
			wanted[k] = map[string]bool{}
		}
		wanted[k][o.GetKind()] = true
	}
	for _, kind := range []string{"AuthorizationPolicy", "MeshTLSAuthentication", "HTTPRoute"} {
		gvr, err := frameworkmesh.Resource(kind)
		if err != nil {
			return err
		}
		var list unstructured.UnstructuredList
		list.SetGroupVersionKind(gvr.GroupVersion().WithKind(kind + "List"))
		err = r.Reader.List(ctx, &list, client.InNamespace(marketNamespace), client.MatchingLabels{marketTenantKey: user.Name, security.RouteControlManagedByLabel: security.RouteControlManagedByValue, security.RouteControlComponentLabel: security.MarketTenantComponentValue})
		if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		for i := range list.Items {
			o := &list.Items[i]
			if wanted[client.ObjectKeyFromObject(o)][kind] || !metav1.IsControlledBy(o, user) {
				continue
			}
			uid, rv := o.GetUID(), o.GetResourceVersion()
			if err := client.IgnoreNotFound(r.Client.Delete(ctx, o, client.Preconditions{UID: &uid, ResourceVersion: &rv})); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *MarketTenantReconciler) reconcileTenant(ctx context.Context, user *iamv1alpha2.User, active bool) error {
	for _, desired := range marketTenantGrants(user.Name, r.DirectAuth) {
		if err := r.reconcileMarketResource(ctx, user, desired, active); err != nil {
			return err
		}
	}
	return nil
}

func (r *MarketTenantReconciler) reconcileMarketResource(ctx context.Context, user *iamv1alpha2.User, desired *unstructured.Unstructured, keep bool) error {
	tenant := user.Name
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(desired.GroupVersionKind())
	key := client.ObjectKeyFromObject(desired)
	err := r.Reader.Get(ctx, key, current)
	switch {
	case !keep && (apierrors.IsNotFound(err) || meta.IsNoMatchError(err)):
		return nil
	case apierrors.IsNotFound(err):
		if user.UID == "" {
			return fmt.Errorf("Market tenant %s has no UID", tenant)
		}
		controller := true
		desired.SetOwnerReferences([]metav1.OwnerReference{{
			APIVersion: iamv1alpha2.SchemeGroupVersion.String(), Kind: "User",
			Name: tenant, UID: user.UID, Controller: &controller,
		}})
		if err := r.Client.Create(ctx, desired); err != nil {
			return err
		}
	case err != nil:
		return err
	case current.GetLabels()[marketTenantKey] != tenant || !metav1.IsControlledBy(current, user):
		// Preserve static Helm objects. Any other collision must fail closed.
		if current.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" &&
			current.GetAnnotations()["meta.helm.sh/release-namespace"] == marketNamespace {
			return nil
		}
		// Older deployments also applied some of the same grants directly.
		// An exact, ownerless policy can satisfy the contract without adoption.
		if len(current.GetOwnerReferences()) == 0 && reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]) {
			return nil
		}
		return fmt.Errorf("Market tenant %s cannot manage %s %s", tenant, current.GetKind(), key)
	case !keep:
		uid := current.GetUID()
		if err := r.Client.Delete(ctx, current, client.Preconditions{UID: &uid}); client.IgnoreNotFound(err) != nil {
			return err
		}
	default:
		desiredSpec := desired.Object["spec"]
		if reflect.DeepEqual(current.Object["spec"], desiredSpec) {
			return nil
		}
		current.Object["spec"] = desiredSpec
		if err := r.Client.Update(ctx, current); err != nil {
			return err
		}
	}
	return nil
}

func marketTenantGrants(tenant string, direct bool) []*unstructured.Unstructured {
	return marketOwned(tenant, frameworkmesh.MarketDirectoryGrants(tenant, direct))
}

const marketLifecycleServer = "app-service-api"

func (r *MarketTenantReconciler) reconcileMarketLifecycle(ctx context.Context, user *iamv1alpha2.User, enabled bool) error {
	if enabled {
		server := &unstructured.Unstructured{}
		server.SetGroupVersionKind(marketServerGVK)
		err := r.Reader.Get(ctx, client.ObjectKey{Namespace: marketNamespace, Name: marketLifecycleServer}, server)
		if client.IgnoreNotFound(err) != nil {
			return err
		}
		selector, _, _ := unstructured.NestedStringMap(server.Object, "spec", "podSelector", "matchLabels")
		access, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
		port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
		protocol, _, _ := unstructured.NestedString(server.Object, "spec", "proxyProtocol")
		enabled = err == nil && server.GetUID() != "" && server.GetDeletionTimestamp() == nil &&
			server.GetAnnotations()["traffic.olares.io/market-lifecycle-auto"] != "disabled" &&
			selector["tier"] == "app-service" && selector["traffic.olares.io/app-service-api-mtls"] == "required" &&
			access == "deny" && port == 6755 && protocol == "HTTP/1"
	}
	if enabled {
		var market appsv1.Deployment
		err := r.Reader.Get(ctx, client.ObjectKey{Namespace: marketNamespace, Name: "market-deployment"}, &market)
		if client.IgnoreNotFound(err) != nil {
			return err
		}
		template := &market.Spec.Template
		enabled = err == nil && market.DeletionTimestamp.IsZero() &&
			template.Spec.ServiceAccountName == "market-sa" && template.Labels[marketMeshLabel] == "required" &&
			template.Annotations["linkerd.io/inject"] == "enabled" &&
			template.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] == "true" &&
			template.Annotations["config.linkerd.io/default-inbound-policy"] == "deny"
		if enabled && (market.Spec.Replicas == nil || *market.Spec.Replicas <= 0 ||
			market.Status.ObservedGeneration != market.Generation || market.Status.Replicas != *market.Spec.Replicas ||
			market.Status.UpdatedReplicas != *market.Spec.Replicas || market.Status.ReadyReplicas != *market.Spec.Replicas) {
			// A staged Server can exist before the Market rollout. Wait for the
			// new native-sidecar replicas, while making no new policy changes.
			return nil
		}
	}
	tenant := user.Name
	progress := marketProgressRoute(tenant)
	if enabled {
		// Helm or an earlier deployment can already own the shared progress
		// route. Grant Market separately, only after validating the target.
		current := &unstructured.Unstructured{}
		current.SetGroupVersionKind(progress.GroupVersionKind())
		err := r.Reader.Get(ctx, client.ObjectKeyFromObject(progress), current)
		if apierrors.IsNotFound(err) {
			err = r.reconcileMarketResource(ctx, user, progress, true)
		} else if err == nil && !marketProgressContractMatches(current, progress) {
			err = fmt.Errorf("unexpected Market progress route contract for tenant %s", tenant)
		}
		if err != nil {
			for _, policy := range marketProgressAccess(tenant) {
				err = errors.Join(err, r.reconcileMarketResource(ctx, user, policy, false))
			}
			return err
		}
	}
	var result error
	for _, resource := range marketLifecycleResources(tenant) {
		result = errors.Join(result, r.reconcileMarketResource(ctx, user, resource, enabled))
	}
	if !enabled {
		result = errors.Join(result, r.removeOwnedMarketProgress(ctx, user, progress))
	}
	return result
}

func (r *MarketTenantReconciler) removeOwnedMarketProgress(ctx context.Context, user *iamv1alpha2.User, desired *unstructured.Unstructured) error {
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(desired.GroupVersionKind())
	err := r.Reader.Get(ctx, client.ObjectKeyFromObject(desired), current)
	if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.GetLabels()[marketTenantKey] != user.Name || !metav1.IsControlledBy(current, user) {
		return nil
	}
	uid := current.GetUID()
	return client.IgnoreNotFound(r.Client.Delete(ctx, current, client.Preconditions{UID: &uid}))
}

func marketProgressRoute(tenant string) *unstructured.Unstructured {
	for _, e := range rules.FrameworkHTTP("tenant-progress") {
		if e.Name == "market-app-progress" {
			return marketRoute(tenant, marketLifecycleServer, e.Name+"-"+tenant, []any{marketTenantMatch(tenant, e.Path, e.PathType, e.Method)})
		}
	}
	panic("validated Market progress rule missing")
}

func marketProgressContractMatches(current, desired *unstructured.Unstructured) bool {
	// Validate the exact route before granting another caller access to it.
	return current.GetDeletionTimestamp() == nil && reflect.DeepEqual(current.Object["spec"], desired.Object["spec"])
}

func marketProgressAccess(tenant string) []*unstructured.Unstructured {
	ns, sa := rules.FrameworkPrincipal("market", "")
	progress := "market-app-progress-" + tenant
	return marketRouteAccess(tenant, "market-progress-api-"+tenant, progress, []any{marketServiceAccount(sa, ns)})
}

func marketLifecycleResources(tenant string) []*unstructured.Unstructured {
	var resources []*unstructured.Unstructured
	for _, group := range rules.MarketGroups() {
		resources = append(resources, marketOwned(tenant, frameworkmesh.MarketLifecycleGrant(tenant, group))...)
	}
	return append(resources, marketProgressAccess(tenant)...)
}

func marketOwned(tenant string, objects []unstructured.Unstructured) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	for i := range objects {
		o := &objects[i]
		o.SetLabels(map[string]string{marketTenantKey: tenant, security.RouteControlManagedByLabel: security.RouteControlManagedByValue, security.RouteControlComponentLabel: security.MarketTenantComponentValue})
		out = append(out, o)
	}
	return out
}

func marketResource(tenant, version, kind, name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": version, "kind": kind,
		"metadata": map[string]any{"name": name, "namespace": marketNamespace, "labels": map[string]any{
			marketTenantKey: tenant, security.RouteControlManagedByLabel: security.RouteControlManagedByValue,
			security.RouteControlComponentLabel: security.MarketTenantComponentValue,
		}},
		"spec": spec,
	}}
}

func marketServiceAccount(name, namespace string) map[string]any {
	return map[string]any{"kind": "ServiceAccount", "name": name, "namespace": namespace}
}

func marketTenantMatch(tenant, path, pathType, method string) map[string]any {
	rule := map[string]any{
		"path":    map[string]any{"type": pathType, "value": path},
		"headers": []any{map[string]any{"type": "Exact", "name": "X-Bfl-User", "value": tenant}},
	}
	if method != "" {
		rule["method"] = method
	}
	return rule
}

func marketRoute(tenant, server, name string, matches []any) *unstructured.Unstructured {
	return marketResource(tenant, "gateway.networking.k8s.io/v1", "HTTPRoute", name, map[string]any{
		"parentRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": server}},
		"rules":      []any{map[string]any{"matches": matches}},
	})
}

func marketRouteAccess(tenant, name, route string, identities []any) []*unstructured.Unstructured {
	return []*unstructured.Unstructured{
		marketResource(tenant, marketPolicyAPI, "MeshTLSAuthentication", name, map[string]any{"identityRefs": identities}),
		marketResource(tenant, marketPolicyAPI, "AuthorizationPolicy", name, map[string]any{
			"targetRef":                  map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": route},
			"requiredAuthenticationRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name}},
		}),
	}
}
