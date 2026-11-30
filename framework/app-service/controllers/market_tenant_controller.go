package controllers

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	appsv1 "k8s.io/api/apps/v1"
	networkingv1 "k8s.io/api/networking/v1"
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
	Client client.Client
	Reader client.Reader
}

func (r *MarketTenantReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Client, r.Reader = mgr.GetClient(), mgr.GetAPIReader()
	return ctrl.NewControllerManagedBy(mgr).Named("market-tenant").For(&iamv1alpha2.User{}).Complete(r)
}

func (r *MarketTenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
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

func (r *MarketTenantReconciler) reconcileTenant(ctx context.Context, user *iamv1alpha2.User, active bool) error {
	tenant := user.Name
	var ingress networkingv1.NetworkPolicy
	err := r.Reader.Get(ctx, client.ObjectKey{Namespace: marketNamespace, Name: "market-backend-mtls-ingress"}, &ingress)
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	// A supplemental policy must never be the first policy to isolate Market.
	// It only extends the framework policy once that policy owns the baseline
	// Chart reader and existing tenant ingress.
	extendIngress := active && err == nil && ingress.DeletionTimestamp.IsZero() &&
		ingress.Spec.PodSelector.MatchLabels[marketMeshLabel] == "required" && ingress.Spec.PodSelector.MatchLabels["app"] == "appstore"
	for _, desired := range marketTenantResources(tenant) {
		keep := active && (desired.GetKind() != "NetworkPolicy" || extendIngress)
		if err := r.reconcileMarketResource(ctx, user, desired, keep); err != nil {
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
		patch := client.MergeFromWithOptions(current.DeepCopy(), client.MergeFromWithOptimisticLock{})
		current.Object["spec"] = desiredSpec
		if err := r.Client.Patch(ctx, current, patch); err != nil {
			return err
		}
	}
	return nil
}

func marketTenantResources(tenant string) []*unstructured.Unstructured {
	namespace := "user-system-" + tenant
	var resources []*unstructured.Unstructured
	for _, grant := range []struct {
		name       string
		matches    []any
		identities []any
	}{
		{"market-provider-" + tenant, []any{marketTenantMatch(tenant, "/app-store/api/v2", "PathPrefix", "")}, []any{marketServiceAccount("bytetrade-sys-ops", namespace)}},
		{"market-model-directory-" + tenant, []any{marketTenantMatch(tenant, "/app-store/api/v2/llm-providers", "Exact", "GET"), marketTenantMatch(tenant, "/app-store/api/v2/installed-apps", "Exact", "GET")},
			[]any{marketServiceAccount("provider-sa", marketNamespace), marketServiceAccount("bytetrade-sys-ops", namespace)}},
	} {
		resources = append(resources, marketRoute(tenant, marketServer, grant.name, grant.matches))
		resources = append(resources, marketRouteAccess(tenant, grant.name, grant.name, grant.identities)...)
	}
	selector := func(labels map[string]any) map[string]any { return map[string]any{"matchLabels": labels} }
	return append(resources, marketResource(tenant, "networking.k8s.io/v1", "NetworkPolicy", "market-backend-tenant-"+tenant, map[string]any{
		"podSelector": selector(map[string]any{"app": "appstore", marketMeshLabel: "required"}),
		"policyTypes": []any{"Ingress"},
		"ingress": []any{map[string]any{
			"from": []any{map[string]any{
				"namespaceSelector": selector(map[string]any{"kubernetes.io/metadata.name": namespace}),
				"podSelector":       selector(map[string]any{"app": "systemserver", "linkerd.io/control-plane-ns": "os-mesh"}),
			}},
			"ports": []any{map[string]any{"port": int64(8080), "protocol": "TCP"}, map[string]any{"port": int64(4143), "protocol": "TCP"}},
		}},
	}))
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
	return marketRoute(tenant, marketLifecycleServer, "market-app-progress-"+tenant,
		[]any{marketTenantMatch(tenant, marketAppPath+"/status$", "RegularExpression", "GET")})
}

func marketProgressContractMatches(current, desired *unstructured.Unstructured) bool {
	// Validate the exact route before granting another caller access to it.
	return current.GetDeletionTimestamp() == nil && reflect.DeepEqual(current.Object["spec"], desired.Object["spec"])
}

const marketAppPath = "^/app-service/v1/apps/[a-z0-9]([a-z0-9-]*[a-z0-9])?"

func marketProgressAccess(tenant string) []*unstructured.Unstructured {
	progress := "market-app-progress-" + tenant
	return marketRouteAccess(tenant, "market-progress-api-"+tenant, progress, []any{marketServiceAccount("market-sa", marketNamespace)})
}

func marketLifecycleResources(tenant string) []*unstructured.Unstructured {
	var resources []*unstructured.Unstructured
	for _, group := range []struct {
		name       string
		operations []string
	}{
		{"market-lifecycle-", []string{"install", "upgrade", "uninstall", "cancel"}},
		{"market-runtime-", []string{"suspend", "resume"}},
	} {
		name := group.name + tenant
		matches := make([]any, 0, len(group.operations))
		for _, operation := range group.operations {
			match := marketTenantMatch(tenant, marketAppPath+"/"+operation+"$", "RegularExpression", "POST")
			if operation == "cancel" {
				match["queryParams"] = []any{map[string]any{"type": "Exact", "name": "type", "value": "operate"}}
			}
			matches = append(matches, match)
		}
		resources = append(resources, marketRoute(tenant, marketLifecycleServer, name, matches))
		resources = append(resources, marketRouteAccess(tenant, name, name, []any{marketServiceAccount("market-sa", marketNamespace)})...)
	}
	return append(resources, marketProgressAccess(tenant)...)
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
