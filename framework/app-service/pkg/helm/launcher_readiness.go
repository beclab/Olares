package helm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

var ErrLauncherPending = errors.New("launcher provisioning is still pending")

type launcherRoute struct{ namespace, name, server, authorization string }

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
	return waitForLauncherRoutes(ctx, dc, []launcherRoute{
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
	return waitForLauncherRoutes(ctx, client, []launcherRoute{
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
	routes := []launcherRoute{
		{space, "bfl-api-frontend-apps", "bfl-api", "bfl-api-frontend-apps"},
		{space, "bfl-api-login-password", "bfl-api", "bfl-api-login-password"},
	}
	// Full app-service API enforcement has its own enrollment prerequisites.
	// Keep compatibility for installers that have not enabled that profile.
	server := schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1beta3", Resource: "servers"}
	if _, err := client.Resource(server).Namespace("os-framework").Get(ctx, "app-service-api", metav1.GetOptions{}); err == nil {
		routes = append(routes, launcherRoute{"os-framework", "bfl-list-" + tenant, "app-service-api", "bfl-list-" + tenant})
		if tenantAPI {
			routes = append(routes, launcherRoute{"os-framework", "launcher-api-" + tenant, "app-service-api", "launcher-api-" + tenant})
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	return waitForLauncherRoutes(ctx, client, routes)
}

func waitForLauncherRoutes(ctx context.Context, client dynamic.Interface, routes []launcherRoute) error {
	resource := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	var pending string
	err := wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		for _, route := range routes {
			pending = route.namespace + "/" + route.name
			obj, err := client.Resource(resource).Namespace(route.namespace).Get(ctx, route.name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if !launcherRouteAccepted(obj, route.server) {
				return false, nil
			}
			if route.name == "activation-provider" && obj.GetLabels()["traffic.olares.io/provider-http"] == "strict" {
				ready, err := strictProviderGuardReady(ctx, client, obj, route)
				if err != nil || !ready {
					return false, err
				}
				continue
			}
			if route.authorization != "" {
				pending = route.namespace + "/" + route.authorization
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
func strictProviderGuardReady(ctx context.Context, client dynamic.Interface, guard *unstructured.Unstructured, route launcherRoute) (bool, error) {
	rules, _, _ := unstructured.NestedSlice(guard.Object, "spec", "rules")
	if !reflect.DeepEqual(rules, []any{map[string]any{"matches": []any{
		map[string]any{"path": map[string]any{"type": "Exact", "value": "/"}},
	}}}) {
		return false, nil
	}
	servers := schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1beta3", Resource: "servers"}
	server, err := client.Resource(servers).Namespace(route.namespace).Get(ctx, route.server, metav1.GetOptions{})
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
	_, err = client.Resource(policies).Namespace(route.namespace).Get(ctx, route.authorization, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	return false, err
}

// An Accepted HTTPRoute can exist before its authentication and authorization
// have been applied. Do not treat it as usable until the bindings are present.
func launcherAuthorizationReady(ctx context.Context, client dynamic.Interface, route launcherRoute) (bool, error) {
	read := func(resource string) (*unstructured.Unstructured, error) {
		gvr := schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1alpha1", Resource: resource}
		return client.Resource(gvr).Namespace(route.namespace).Get(ctx, route.authorization, metav1.GetOptions{})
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
		!reflect.DeepEqual(target, map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": route.name}) ||
		!reflect.DeepEqual(refs, []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": route.authorization}}) {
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

func launcherRouteAccepted(obj *unstructured.Unstructured, server string) bool {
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

// RecoverLauncherUpgrade reconciles an abandoned, equivalent pending upgrade.
// Never undo manifests or values from a different revision automatically.
func RecoverLauncherUpgrade(ctx context.Context, cfg *action.Configuration, name string) error {
	latest, err := cfg.Releases.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil
	}
	if err != nil || !latest.Info.Status.IsPending() {
		return err
	}
	deployed, err := cfg.Releases.Deployed(name)
	if err != nil && !errors.Is(err, driver.ErrNoDeployedReleases) {
		return err
	}
	if !recoverableLauncherUpgrade(latest, deployed, time.Now()) {
		return fmt.Errorf("%w: launcher %s revision %d is %s", ErrLauncherPending, name, latest.Version, latest.Info.Status)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The recovered revision is equivalent to the deployed revision; rollback
	// creates a new Helm revision without removing live resources or storage.
	rollback := action.NewRollback(cfg)
	rollback.Version = deployed.Version
	rollback.DisableHooks = true
	rollback.Wait = true
	rollback.Timeout = time.Minute
	if err := rollback.Run(name); err != nil {
		return fmt.Errorf("recover launcher %s revision %d: %w", name, latest.Version, err)
	}
	return nil
}

func recoverableLauncherUpgrade(latest, deployed *release.Release, now time.Time) bool {
	return deployed != nil && latest.Info.Status == release.StatusPendingUpgrade &&
		!latest.Info.LastDeployed.IsZero() && now.Sub(latest.Info.LastDeployed.Time) >= 15*time.Minute &&
		latest.Version == deployed.Version+1 && latest.Manifest == deployed.Manifest &&
		reflect.DeepEqual(latest.Config, deployed.Config)
}
