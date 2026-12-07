package userspace

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var ErrTenantActivationPending = errors.New("tenant activation is still pending")

type activationRoute struct {
	namespace, name, parent, grant string
	identities                     []string
}

func (c *Creator) waitForAppServiceAppList(ctx context.Context) error {
	const namespace, serverName = "os-framework", "app-service-api"
	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(security.AppServiceAPIServerGVK)
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: serverName}, server)
	if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: read App Service API Server: %w", ErrTenantActivationPending, err)
	}
	if !security.IsStrictAppServiceAPIServer(server) {
		return fmt.Errorf("%w: App Service API Server must deny unapproved HTTP on port 6755", ErrTenantActivationPending)
	}

	name := "bfl-list-" + c.user
	space := "user-space-" + c.user
	check := activationRoute{namespace, name, serverName, name, []string{space + "/bytetrade-controller"}}
	routeDescription := "Linkerd route " + namespace + "/" + name
	pending := routeDescription
	err = wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		pending = routeDescription
		ok, err := activationRouteReady(ctx, c.Client, check)
		if err != nil || !ok {
			return false, err
		}
		pending = "BFL ingress for App Service"
		var p netv1.NetworkPolicy
		err = c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: catalog.Prefix + "olares-bfl-list-" + c.user}, &p)
		if err != nil {
			return false, client.IgnoreNotFound(err)
		}
		want := catalog.BFLAppListIngress(c.user)
		var namespace corev1.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: space}, &namespace); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		return namespace.UID != "" && namespace.DeletionTimestamp.IsZero() && p.Labels[catalog.OwnerLabel] == catalog.Owner &&
			p.Labels[catalog.BFLNamespaceUIDLabel] == string(namespace.UID) && p.DeletionTimestamp.IsZero() && reflect.DeepEqual(p.Spec, want.Spec), nil
	})
	if err != nil {
		return fmt.Errorf("%w: waiting for %s: %w", ErrTenantActivationPending, pending, err)
	}
	return nil
}

func tenantAppServiceIngressReady(ctx context.Context, reader client.Reader, tenant string) (bool, error) {
	var namespace corev1.Namespace
	if err := reader.Get(ctx, client.ObjectKey{Name: "user-system-" + tenant}, &namespace); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	if namespace.UID == "" || !namespace.DeletionTimestamp.IsZero() {
		return false, nil
	}
	for _, name := range []string{security.TenantSystemServerAppServiceIngressName(tenant), catalog.Prefix + security.SystemServerAppServiceIngressName, security.SystemServerAppServiceIngressName} {
		var policy netv1.NetworkPolicy
		err := reader.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: name}, &policy)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if security.HasSystemServerAppServiceIngressForTenant(&policy, tenant, namespace.UID) {
			return true, nil
		}
		if !security.IsSystemServerAppServiceIngress(&policy) {
			return false, nil
		}
	}
	return false, nil
}

func (c *Creator) waitForActivationMesh(ctx context.Context) error {
	var marker corev1.ConfigMap
	err := c.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: "prepare-tenant-activation-mesh"}, &marker)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	space := "user-space-" + c.user
	frontend := space + "/system-frontend"
	wizard := space + "/bfl-wizard"
	routes := []activationRoute{
		{space, "bfl-api-frontend-apps", "bfl-api", "bfl-api-frontend-apps", []string{frontend, wizard}},
		{"os-framework", "auth-reset-" + c.user, "auth-backend-http", "auth-reset-" + c.user, []string{space + "/bytetrade-controller", frontend}},
		{"os-framework", "bfl-list-" + c.user, "app-service-api", "bfl-list-" + c.user, []string{space + "/bytetrade-controller"}},
		{"os-framework", "vault-public-rpc", "vault-public-rpc", "vault-rpc-" + c.user, []string{wizard, frontend}},
		{"os-framework", "vault-public-rpc-preflight", "vault-public-rpc", "vault-preflight-" + c.user, []string{wizard}},
	}
	pending := ""
	err = wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		for _, route := range routes {
			pending = route.namespace + "/" + route.name
			ok, err := activationRouteReady(ctx, c.Client, route)
			if err != nil || !ok {
				return false, err
			}
		}
		for _, workload := range []struct{ namespace, label, value, identity string }{
			{space, "tier", "bfl", "bytetrade-controller"},
			{space, "app", "wizard", "bfl-wizard"},
			{space, "app", "olares-app", "system-frontend"},
		} {
			pending = workload.namespace + "/" + workload.value
			var pods corev1.PodList
			err := c.List(ctx, &pods, client.InNamespace(workload.namespace), client.MatchingLabels{workload.label: workload.value})
			if err != nil {
				return false, err
			}
			if !slices.ContainsFunc(pods.Items, func(pod corev1.Pod) bool {
				return activationPodReady(pod, workload.identity)
			}) {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("%w: waiting for %s: %w", ErrTenantActivationPending, pending, err)
	}
	return nil
}

func activationPodReady(pod corev1.Pod, identity string) bool {
	if !pod.DeletionTimestamp.IsZero() || pod.Spec.ServiceAccountName != identity ||
		pod.Labels["linkerd.io/control-plane-ns"] != "os-mesh" {
		return false
	}
	ready := slices.ContainsFunc(pod.Status.Conditions, func(cond corev1.PodCondition) bool {
		return cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue
	})
	proxyReady := func(status corev1.ContainerStatus) bool {
		return status.Name == "linkerd-proxy" && status.Ready
	}
	return ready && (slices.ContainsFunc(pod.Status.ContainerStatuses, proxyReady) ||
		slices.ContainsFunc(pod.Status.InitContainerStatuses, proxyReady))
}

func activationRouteReady(ctx context.Context, kube client.Reader, check activationRoute) (bool, error) {
	get := func(group, version, kind, name string) (*unstructured.Unstructured, error) {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(schema.GroupVersionKind{Group: group, Version: version, Kind: kind})
		if err := kube.Get(ctx, client.ObjectKey{Namespace: check.namespace, Name: name}, obj); err != nil {
			return nil, client.IgnoreNotFound(err)
		}
		if !obj.GetDeletionTimestamp().IsZero() {
			return nil, nil
		}
		return obj, nil
	}
	const gateway = "gateway.networking.k8s.io"
	const policy = "policy.linkerd.io"
	route, err := get(gateway, "v1", "HTTPRoute", check.name)
	appList := check.parent == "app-service-api" && strings.HasPrefix(check.name, "bfl-list-")
	if err != nil || route == nil || !acceptedActivationParent(route, check.parent, appList) {
		return false, err
	}
	if appList && !exactAppListRoute(route, check) {
		return false, nil
	}
	grant, err := get(policy, "v1alpha1", "AuthorizationPolicy", check.grant)
	if err != nil || grant == nil {
		return false, err
	}
	target, _, _ := unstructured.NestedStringMap(grant.Object, "spec", "targetRef")
	refs, _, _ := unstructured.NestedSlice(grant.Object, "spec", "requiredAuthenticationRefs")
	if target["group"] != gateway || target["kind"] != "HTTPRoute" || target["name"] != check.name || len(refs) != 1 {
		return false, nil
	}
	ref, ok := refs[0].(map[string]any)
	if !ok || ref["group"] != policy || ref["kind"] != "MeshTLSAuthentication" || ref["name"] != check.grant || ref["namespace"] != nil {
		return false, nil
	}
	auth, err := get(policy, "v1alpha1", "MeshTLSAuthentication", check.grant)
	if err != nil || auth == nil {
		return false, err
	}
	identities, _, _ := unstructured.NestedStringSlice(auth.Object, "spec", "identities")
	refs, _, _ = unstructured.NestedSlice(auth.Object, "spec", "identityRefs")
	if len(identities) != 0 || len(refs) != len(check.identities) {
		return false, nil
	}
	var actual []string
	for _, raw := range refs {
		ref, ok := raw.(map[string]any)
		namespace, name, kind := ref["namespace"], ref["name"], ref["kind"]
		if !ok || kind != "ServiceAccount" {
			return false, nil
		}
		actual = append(actual, fmt.Sprintf("%s/%s", namespace, name))
	}
	slices.Sort(actual)
	want := slices.Clone(check.identities)
	slices.Sort(want)
	return slices.Equal(actual, want), nil
}

func exactAppListRoute(route *unstructured.Unstructured, check activationRoute) bool {
	tenant := strings.TrimPrefix(check.name, "bfl-list-")
	return reflect.DeepEqual(route.Object["spec"], map[string]any{
		"parentRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": check.parent}},
		"rules": []any{map[string]any{"matches": []any{map[string]any{
			"method": "GET", "path": map[string]any{"type": "Exact", "value": "/app-service/v1/user-apps/" + tenant},
		}}}},
	})
}

func acceptedActivationParent(route *unstructured.Unstructured, server string, allowUnobservedGeneration bool) bool {
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	for _, value := range parents {
		parent, ok := value.(map[string]any)
		if !ok || parent["controllerName"] != "linkerd.io/policy-controller" {
			continue
		}
		ref, _, _ := unstructured.NestedStringMap(parent, "parentRef")
		if ref["group"] != "policy.linkerd.io" || ref["kind"] != "Server" || ref["name"] != server ||
			(ref["namespace"] != "" && ref["namespace"] != route.GetNamespace()) {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		for _, value := range conditions {
			cond, ok := value.(map[string]any)
			// The existing launcher accepts older Linkerd status objects that omit
			// this field. The App Service app-list route still verifies its exact spec.
			if ok && cond["type"] == "Accepted" && cond["status"] == "True" &&
				(cond["observedGeneration"] == route.GetGeneration() || allowUnobservedGeneration && cond["observedGeneration"] == nil) {
				return true
			}
		}
	}
	return false
}
