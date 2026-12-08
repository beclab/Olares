// Package launcher checks that Linkerd has attached the routes and grants needed for tenant provisioning.
package launcher

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

var ErrLauncherPending = errors.New("launcher provisioning is still pending")

// Route describes a Linkerd Server attachment and its optional authorization.
type Route struct{ Namespace, Name, Server, Authorization string }

// WaitForDirectAuth waits for the receiver and the tenant's mTLS grants.
func WaitForDirectAuth(ctx context.Context, config *rest.Config, space string) error {
	tenant, ok := strings.CutPrefix(space, "user-space-")
	if !ok {
		return fmt.Errorf("invalid tenant namespace %q", space)
	}
	dc, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	var pending error
	err = wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		var failure error
		pending = frameworkmesh.CheckTenantAuth(tenant, func(kind, name string) (*unstructured.Unstructured, error) {
			resource, err := frameworkmesh.Resource(kind)
			if err != nil {
				failure = err
				return nil, err
			}
			obj, err := dc.Resource(resource).Namespace(frameworkmesh.Namespace).Get(ctx, name, metav1.GetOptions{})
			if err != nil && !apierrors.IsNotFound(err) {
				failure = err
			}
			return obj, err
		})
		return pending == nil, failure
	})
	if err != nil {
		return fmt.Errorf("wait for tenant Auth policies (%v): %w", pending, err)
	}
	// The catalog binds these grants to the live Wizard and desktop Deployments.
	// Wait after installing their charts, so launcher enrollment cannot deadlock.
	return WaitForRoutes(ctx, dc, []Route{
		{"os-framework", "authelia-entry-verify", "authelia-entry-verify", "authelia-entry-verify"},
		{"os-framework", "vault-public-rpc", "vault-public-rpc", "vault-rpc-" + tenant},
		{"os-framework", "vault-public-rpc-preflight", "vault-public-rpc", "vault-preflight-" + tenant},
	})
}

// WaitForTenantActivationPolicies checks the port-specific routes before the
// installer or tenant controller reports provisioning complete.
func WaitForTenantActivationPolicies(ctx context.Context, config *rest.Config, space string) error {
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	system := "user-system-" + strings.TrimPrefix(space, "user-space-")
	return WaitForRoutes(ctx, client, []Route{
		{system, "activation-password", "systemserver-existing-28080", "activation-password"},
		{system, "activation-password-deny", "systemserver-existing-28080", ""},
		{system, "activation-provider", "systemserver-existing-28080", "activation-provider"},
		{system, "activation-login", "systemserver-existing-9091", "activation-login"},
		{system, "activation-vault", "systemserver-existing-3000", "activation-vault"},
		{system, "activation-vault-preflight", "systemserver-existing-3000", "activation-vault-preflight"},
	})
}

// WaitForLauncherPolicies waits for the Linkerd controller to attach the routes
// before the launcher can select the strict BFL Server.
func WaitForLauncherPolicies(ctx context.Context, config *rest.Config, space string, tenantAPI bool) error {
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	tenant := strings.TrimPrefix(space, "user-space-")
	routes := []Route{
		{space, "bfl-api-frontend-apps", "bfl-api", "bfl-api-frontend-apps"},
		{space, "bfl-api-login-password", "bfl-api", "bfl-api-login-password"},
	}
	// Full app-service API enforcement has its own enrollment prerequisites.
	// Keep compatibility for installers that have not enabled that profile.
	server := schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1beta3", Resource: "servers"}
	if _, err := client.Resource(server).Namespace("os-framework").Get(ctx, "app-service-api", metav1.GetOptions{}); err == nil {
		routes = append(routes, Route{"os-framework", "bfl-list-" + tenant, "app-service-api", "bfl-list-" + tenant})
		if tenantAPI {
			routes = append(routes, Route{"os-framework", "launcher-api-" + tenant, "app-service-api", "launcher-api-" + tenant})
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	return WaitForRoutes(ctx, client, routes)
}

func WaitForRoutes(ctx context.Context, client dynamic.Interface, routes []Route) error {
	resource := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	var pending string
	err := wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		for _, route := range routes {
			pending = route.Namespace + "/" + route.Name
			obj, err := client.Resource(resource).Namespace(route.Namespace).Get(ctx, route.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if !RouteAccepted(obj, route.Server) {
				return false, nil
			}
			if route.Name == "activation-provider" && obj.GetLabels()["traffic.olares.io/provider-http"] == "strict" {
				ready, err := strictProviderGuardReady(ctx, client, obj, route)
				if err != nil || !ready {
					return false, err
				}
				continue
			}
			if route.Authorization != "" {
				pending = route.Namespace + "/" + route.Authorization
				ready, err := launcherAuthorizationReady(ctx, client, route)
				if err != nil || !ready {
					return false, err
				}
			}
		}
		return true, nil
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: waiting for Linkerd attachment %s: %w", ErrLauncherPending, pending, err)
	}
	if err != nil {
		return fmt.Errorf("waiting for Linkerd attachment %s: %w", pending, err)
	}
	return nil
}

// The Provider readiness anchor requires a root route with no attached
// authorization.
func strictProviderGuardReady(ctx context.Context, client dynamic.Interface, guard *unstructured.Unstructured, route Route) (bool, error) {
	rules, _, _ := unstructured.NestedSlice(guard.Object, "spec", "rules")
	if !reflect.DeepEqual(rules, []any{map[string]any{"matches": []any{
		map[string]any{"path": map[string]any{"type": "Exact", "value": "/"}},
	}}}) {
		return false, nil
	}
	servers := schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1beta3", Resource: "servers"}
	server, err := client.Resource(servers).Namespace(route.Namespace).Get(ctx, route.Server, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	access, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
	port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
	protocol, _, _ := unstructured.NestedString(server.Object, "spec", "proxyProtocol")
	selector, _, _ := unstructured.NestedMap(server.Object, "spec", "podSelector")
	if server.GetDeletionTimestamp() != nil || access != "deny" || port != 28080 || protocol != "HTTP/1" ||
		!reflect.DeepEqual(selector, map[string]any{"matchLabels": map[string]any{"app": "systemserver"}}) {
		return false, nil
	}
	policies := schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1alpha1", Resource: "authorizationpolicies"}
	_, err = client.Resource(policies).Namespace(route.Namespace).Get(ctx, route.Authorization, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	return false, err
}

// An Accepted HTTPRoute can exist before its authentication and authorization
// have been applied. Do not treat it as usable until the bindings are present.
func launcherAuthorizationReady(ctx context.Context, client dynamic.Interface, route Route) (bool, error) {
	read := func(resource string) (*unstructured.Unstructured, error) {
		gvr := schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1alpha1", Resource: resource}
		return client.Resource(gvr).Namespace(route.Namespace).Get(ctx, route.Authorization, metav1.GetOptions{})
	}
	policy, err := read("authorizationpolicies")
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	target, _, _ := unstructured.NestedMap(policy.Object, "spec", "targetRef")
	refs, _, _ := unstructured.NestedSlice(policy.Object, "spec", "requiredAuthenticationRefs")
	if policy.GetDeletionTimestamp() != nil ||
		!reflect.DeepEqual(target, map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": route.Name}) ||
		!reflect.DeepEqual(refs, []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": route.Authorization}}) {
		return false, nil
	}
	authentication, err := read("meshtlsauthentications")
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	identities, _, _ := unstructured.NestedStringSlice(authentication.Object, "spec", "identities")
	refs, _, _ = unstructured.NestedSlice(authentication.Object, "spec", "identityRefs")
	return authentication.GetDeletionTimestamp() == nil && (len(identities) != 0 || len(refs) != 0), nil
}

// RouteAccepted verifies that Linkerd accepted this route for the requested Server.
func RouteAccepted(obj *unstructured.Unstructured, server string) bool {
	if obj.GetDeletionTimestamp() != nil {
		return false
	}
	parents, _, _ := unstructured.NestedSlice(obj.Object, "status", "parents")
	for _, raw := range parents {
		parent, ok := raw.(map[string]any)
		if !ok || parent["controllerName"] != "linkerd.io/policy-controller" {
			continue
		}
		ref, _, _ := unstructured.NestedMap(parent, "parentRef")
		if ref["group"] != "policy.linkerd.io" || ref["kind"] != "Server" || ref["name"] != server ||
			(ref["namespace"] != nil && ref["namespace"] != obj.GetNamespace()) {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		for _, raw := range conditions {
			condition, ok := raw.(map[string]any)
			if ok && condition["type"] == "Accepted" && condition["status"] == "True" &&
				(condition["observedGeneration"] == nil || condition["observedGeneration"] == obj.GetGeneration()) {
				return true
			}
		}
	}
	return false
}
