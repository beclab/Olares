package controllers

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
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

	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(marketServerGVK)
	if err := r.Reader.Get(ctx, client.ObjectKey{Namespace: marketNamespace, Name: marketServer}, server); err != nil {
		if apierrors.IsNotFound(err) {
			if active {
				return ctrl.Result{RequeueAfter: 2 * time.Minute}, nil
			}
			return ctrl.Result{}, r.reconcileTenant(ctx, &user, false)
		}
		if meta.IsNoMatchError(err) {
			if active {
				return ctrl.Result{RequeueAfter: 2 * time.Minute}, nil
			}
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	if server.GetUID() == "" || server.GetDeletionTimestamp() != nil {
		return ctrl.Result{RequeueAfter: 2 * time.Minute}, nil
	}
	if !active {
		return ctrl.Result{}, r.reconcileTenant(ctx, &user, false)
	}
	selector, _, _ := unstructured.NestedStringMap(server.Object, "spec", "podSelector", "matchLabels")
	access, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
	port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
	protocol, _, _ := unstructured.NestedString(server.Object, "spec", "proxyProtocol")
	if selector["app"] != "appstore" || selector[marketMeshLabel] != "required" || access != "deny" || port != 8080 || protocol != "HTTP/1" {
		return ctrl.Result{}, fmt.Errorf("Market Server does not match the strict backend contract")
	}
	return ctrl.Result{RequeueAfter: 2 * time.Minute}, r.reconcileTenant(ctx, &user, true)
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
		current := &unstructured.Unstructured{}
		current.SetGroupVersionKind(desired.GroupVersionKind())
		key := client.ObjectKeyFromObject(desired)
		err := r.Reader.Get(ctx, key, current)
		switch {
		case !keep && (apierrors.IsNotFound(err) || meta.IsNoMatchError(err)):
			continue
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
				continue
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
				continue
			}
			patch := client.MergeFromWithOptions(current.DeepCopy(), client.MergeFromWithOptimisticLock{})
			current.Object["spec"] = desiredSpec
			if err := r.Client.Patch(ctx, current, patch); err != nil {
				return err
			}
		}
	}
	return nil
}

func marketTenantResources(tenant string) []*unstructured.Unstructured {
	namespace := "user-system-" + tenant
	makeResource := func(version, kind, name string, spec map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": version, "kind": kind,
			"metadata": map[string]any{"name": name, "namespace": marketNamespace, "labels": map[string]any{
				marketTenantKey: tenant, security.RouteControlManagedByLabel: security.RouteControlManagedByValue,
				security.RouteControlComponentLabel: security.MarketTenantComponentValue,
			}},
			"spec": spec,
		}}
	}
	sa := func(name, ns string) map[string]any {
		return map[string]any{"kind": "ServiceAccount", "name": name, "namespace": ns}
	}
	match := func(path, pathType, method string) map[string]any {
		rule := map[string]any{
			"path":    map[string]any{"type": pathType, "value": path},
			"headers": []any{map[string]any{"type": "Exact", "name": "X-Bfl-User", "value": tenant}},
		}
		if method != "" {
			rule["method"] = method
		}
		return rule
	}
	var resources []*unstructured.Unstructured
	for _, grant := range []struct {
		name       string
		matches    []any
		identities []any
	}{
		{"market-provider-" + tenant, []any{match("/app-store/api/v2", "PathPrefix", "")}, []any{sa("bytetrade-sys-ops", namespace)}},
		{"market-model-directory-" + tenant, []any{match("/app-store/api/v2/llm-providers", "Exact", "GET"), match("/app-store/api/v2/installed-apps", "Exact", "GET")},
			[]any{sa("provider-sa", marketNamespace), sa("bytetrade-sys-ops", namespace)}},
	} {
		resources = append(resources,
			makeResource("gateway.networking.k8s.io/v1", "HTTPRoute", grant.name, map[string]any{
				"parentRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": marketServer}},
				"rules":      []any{map[string]any{"matches": grant.matches}},
			}),
			makeResource(marketPolicyAPI, "MeshTLSAuthentication", grant.name, map[string]any{"identityRefs": grant.identities}),
			makeResource(marketPolicyAPI, "AuthorizationPolicy", grant.name, map[string]any{
				"targetRef":                  map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": grant.name},
				"requiredAuthenticationRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": grant.name}},
			}),
		)
	}
	selector := func(labels map[string]any) map[string]any { return map[string]any{"matchLabels": labels} }
	return append(resources, makeResource("networking.k8s.io/v1", "NetworkPolicy", "market-backend-tenant-"+tenant, map[string]any{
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
