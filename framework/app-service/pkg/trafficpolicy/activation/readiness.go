package activation

import (
	"context"
	"errors"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy"
	"os"
	"reflect"
	"slices"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var ErrTenantActivationPending = errors.New("tenant activation is still pending")

type activationRoute struct {
	namespace, name, parent, grant string
	identities                     []string
}

// TenantReadiness evaluates one current observation. Polling belongs to the caller.
func TenantReadiness(ctx context.Context, r client.Reader, check, space string) error {
	user, ok := strings.CutPrefix(space, "user-space-")
	if !ok || !catalog.WizardNamespace(space) {
		return fmt.Errorf("invalid tenant namespace")
	}
	if check == "app-list" {
		return appListReady(ctx, r, user)
	}
	if check != "tenant-workloads" {
		return fmt.Errorf("unknown tenant observation %q", check)
	}
	if os.Getenv(platform.RequiredEnv) == "true" {
		if err := trafficpolicy.VerifyActivationGrants(ctx, r, space); err != nil {
			return fmt.Errorf("%w: %w", ErrTenantActivationPending, err)
		}
	} else {
		var marker corev1.ConfigMap
		if err := r.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: "prepare-tenant-activation-mesh"}, &marker); err != nil {
			return client.IgnoreNotFound(err)
		}
	}
	frontend := space + "/system-frontend"
	wizard := space + "/bfl-wizard"
	routes := []activationRoute{
		{space, "bfl-api-frontend-apps", "bfl-api", "bfl-api-frontend-apps", []string{frontend, wizard}},
		{"os-framework", "auth-reset-" + user, "auth-backend-http", "auth-reset-" + user, []string{space + "/bytetrade-controller", frontend}},
		{"os-framework", "bfl-list-" + user, "app-service-api", "bfl-list-" + user, []string{space + "/bytetrade-controller"}},
		{"os-framework", "vault-public-rpc", "vault-public-rpc", "vault-rpc-" + user, []string{wizard, frontend}},
		{"os-framework", "vault-public-rpc-preflight", "vault-public-rpc", "vault-preflight-" + user, []string{wizard}},
	}

	for _, route := range routes {
		ok, err := activationRouteReady(ctx, r, route)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: Linkerd route %s/%s", ErrTenantActivationPending, route.namespace, route.name)
		}
	}
	for _, workload := range []struct{ key, name, account string }{{"tier", "bfl", "bytetrade-controller"}, {"app", "wizard", "bfl-wizard"}, {"app", "olares-app", "system-frontend"}} {
		var pods corev1.PodList
		if err := r.List(ctx, &pods, client.InNamespace(space), client.MatchingLabels{workload.key: workload.name}); err != nil {
			return err
		}
		if !slices.ContainsFunc(pods.Items, func(p corev1.Pod) bool { return activationPodReady(p, workload.account) }) {
			return fmt.Errorf("%w: %s/%s", ErrTenantActivationPending, space, workload.name)
		}
	}
	return nil
}

func appListReady(ctx context.Context, r client.Reader, user string) error {
	const ns = "os-framework"
	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(security.AppServiceAPIServerGVK)
	err := r.Get(ctx, client.ObjectKey{Namespace: ns, Name: "app-service-api"}, server)
	if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		if os.Getenv(platform.RequiredEnv) == "true" {
			return ErrTenantActivationPending
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !security.IsStrictAppServiceAPIServer(server) {
		return fmt.Errorf("%w: App Service API Server must deny unapproved HTTP on port 6755", ErrTenantActivationPending)
	}
	space, name := "user-space-"+user, "bfl-list-"+user
	check := activationRoute{ns, name, "app-service-api", name, []string{space + "/bytetrade-controller"}}
	ok, err := activationRouteReady(ctx, r, check)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: Linkerd route %s/%s", ErrTenantActivationPending, ns, name)
	}
	var p netv1.NetworkPolicy
	err = r.Get(ctx, client.ObjectKey{Namespace: ns, Name: catalog.Prefix + "olares-bfl-list-" + user}, &p)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	var namespace corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: space}, &namespace); err != nil {
		return err
	}
	want := catalog.BFLAppListIngress(user)
	if namespace.UID == "" || !namespace.DeletionTimestamp.IsZero() || p.Labels[catalog.OwnerLabel] != catalog.Owner ||
		p.Labels[catalog.BFLNamespaceUIDLabel] != string(namespace.UID) || !p.DeletionTimestamp.IsZero() || !reflect.DeepEqual(p.Spec, want.Spec) {
		return fmt.Errorf("%w: BFL ingress for App Service", ErrTenantActivationPending)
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
	if err != nil || route == nil || !frameworkmesh.ServerRouteAccepted(route, check.parent, appList) {
		return false, err
	}
	if os.Getenv(platform.RequiredEnv) == "true" && !exactActivationRoute(route, check) {
		return false, nil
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

// Compare the complete reviewed match so an unrelated Accepted route cannot
// satisfy readiness. In particular preflight must not inherit the POST grant.
func exactActivationRoute(route *unstructured.Unstructured, check activationRoute) bool {
	var paths, methods []string
	switch {
	case check.name == "bfl-api-frontend-apps":
		paths = []string{"/bfl/backend/v1/myapps"}
		methods = []string{"POST", "OPTIONS"}
	case strings.HasPrefix(check.name, "auth-reset-"):
		paths = []string{"/api/reset/" + strings.TrimPrefix(check.name, "auth-reset-") + "/password"}
		methods = []string{"POST"}
	case check.name == "vault-public-rpc", check.name == "vault-public-rpc-preflight":
		paths = []string{"/server", "/server/"}
		methods = []string{"POST"}
		if check.name == "vault-public-rpc-preflight" {
			methods[0] = "OPTIONS"
		}
	case strings.HasPrefix(check.name, "bfl-list-"):
		return exactAppListRoute(route, check)
	default:
		return false
	}
	reviewed := systemrules.Route{Paths: paths, Methods: methods}
	expected := frameworkmesh.ActivationObjects(check.parent, check.name, check.grant, reviewed.Matches(), nil, true)
	return reflect.DeepEqual(route.Object["spec"], expected[0].Object["spec"])
}
