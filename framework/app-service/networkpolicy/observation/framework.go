package observation

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

const frameworkRelease = fm.Namespace

func FrameworkPolicies(ctx context.Context, client dynamic.Interface, objects []unstructured.Unstructured, routeName, serverName string, includeTransport bool) (bool, error) {
	routes := map[string]string{}
	groups := map[string]schema.GroupVersionResource{
		"HTTPRoute":             {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"},
		"AuthorizationPolicy":   {Group: "policy.linkerd.io", Version: "v1alpha1", Resource: "authorizationpolicies"},
		"MeshTLSAuthentication": {Group: "policy.linkerd.io", Version: "v1alpha1", Resource: "meshtlsauthentications"},
	}
	if includeTransport {
		groups["NetworkPolicy"] = schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"}
		groups["Server"] = schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1beta3", Resource: "servers"}
	}
	var transportSources []unstructured.Unstructured
	expected := map[string]map[string]*unstructured.Unstructured{}
	for kind := range groups {
		expected[kind] = map[string]*unstructured.Unstructured{}
	}
	for i := range objects {
		obj := objects[i]
		kind := obj.GetKind()
		if _, ok := groups[kind]; !ok || obj.GetNamespace() != frameworkRelease {
			continue
		}
		transportSources = append(transportSources, obj)
		expected[kind][obj.GetName()] = &obj
		if kind == "HTTPRoute" {
			parents, _, _ := unstructured.NestedSlice(obj.Object, "spec", "parentRefs")
			for _, raw := range parents {
				parent, _ := raw.(map[string]any)
				if name, _ := parent["name"].(string); parent["group"] == "policy.linkerd.io" && parent["kind"] == "Server" && name != "" {
					routes[obj.GetName()] = name
				}
			}
		}
	}
	derived := includeTransport && len(expected["NetworkPolicy"]) == 0
	if derived {
		for _, p := range catalog.MeshPolicies(frameworkRelease, transportSources) {
			expected["NetworkPolicy"][catalog.Prefix+p.Name] = nil
		}
	}
	if routes[routeName] != serverName {
		return false, fmt.Errorf("missing %s route for %s", routeName, serverName)
	}
	if includeTransport && (expected["Server"][serverName] == nil || len(expected["NetworkPolicy"]) == 0) {
		return false, fmt.Errorf("missing transport policy for %s", serverName)
	}
	for name := range routes {
		for _, kind := range []string{"HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
			if expected[kind][name] == nil {
				return false, fmt.Errorf("framework is missing %s/%s", kind, name)
			}
		}
	}
	live := make(map[string][]unstructured.Unstructured, len(groups))
	var sources []unstructured.Unstructured
	for kind, resource := range groups {
		if !derived && len(expected[kind]) == 0 {
			continue
		}
		list, err := client.Resource(resource).Namespace(frameworkRelease).List(ctx, metav1.ListOptions{})
		if err != nil {
			return false, err
		}
		live[kind] = list.Items
		if derived && kind != "NetworkPolicy" {
			sources = append(sources, list.Items...)
		}
	}
	// Runtime enrollment can add other tenants after Helm rendered this
	// release. Verify the entire live policy against the same compiler, then
	// independently verify each required Helm route and identity below.
	if derived {
		for name := range expected["NetworkPolicy"] {
			expected["NetworkPolicy"][name] = nil
		}
		for _, p := range catalog.MeshPolicies(frameworkRelease, sources) {
			name := catalog.Prefix + p.Name
			if _, required := expected["NetworkPolicy"][name]; !required {
				continue
			}
			fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&p)
			if err != nil {
				return false, err
			}
			expected["NetworkPolicy"][name] = &unstructured.Unstructured{Object: fields}
		}
	}
	for kind, items := range live {
		found := map[string]bool{}
		for i := range items {
			obj := &items[i]
			name := obj.GetName()
			if expected[kind][name] == nil || obj.GetDeletionTimestamp() != nil {
				continue
			}
			if kind == "NetworkPolicy" && strings.HasPrefix(name, catalog.Prefix) && obj.GetLabels()[catalog.OwnerLabel] != catalog.Owner {
				continue
			}
			found[name] = reflect.DeepEqual(expected[kind][name].Object["spec"], obj.Object["spec"]) &&
				(kind != "HTTPRoute" || launcher.RouteAccepted(obj, routes[name]))
		}
		for name := range expected[kind] {
			if !found[name] {
				return false, nil
			}
		}
	}
	return true, nil
}

func OwnedPolicies(ctx context.Context, dc dynamic.Interface, ns, record string, objects []unstructured.Unstructured) (bool, error) {
	byKind := make(map[string][]unstructured.Unstructured)
	for _, policy := range objects {
		byKind[policy.GetKind()] = append(byKind[policy.GetKind()], policy)
	}
	if len(byKind) == 0 {
		return true, nil
	}
	for kind, policies := range byKind {
		gvr, _ := fm.Resource(kind)
		list, err := dc.Resource(gvr).Namespace(ns).List(ctx, metav1.ListOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		byName := map[string]*unstructured.Unstructured{}
		for i := range list.Items {
			o := &list.Items[i]
			byName[o.GetName()] = o
		}
		for _, want := range policies {

			live := byName[want.GetName()]
			if live == nil || live.GetDeletionTimestamp() != nil || live.GetLabels()[catalog.OwnerLabel] != catalog.Owner ||
				live.GetLabels()[fm.MigratedLabel] != record || live.GetAnnotations()["helm.sh/resource-policy"] != "keep" || !reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
				return false, nil
			}
		}
	}
	return true, nil
}

func MarketLifecycle(ctx context.Context, policy dynamic.Interface) (string, error) {
	tenants, err := policy.Resource(schema.GroupVersionResource{Group: "iam.kubesphere.io", Version: "v1alpha2", Resource: "users"}).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("list Market tenants: %w", err)
	}
	for i := range tenants.Items {
		user := &tenants.Items[i]
		tenant := user.GetName()
		state, _, _ := unstructured.NestedString(user.Object, "status", "state")
		// Match MarketTenantReconciler's name and activation requirements.
		if len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 ||
			user.GetDeletionTimestamp() != nil || state != "Created" ||
			user.GetAnnotations()["bytetrade.io/wizard-status"] != "completed" {
			continue
		}
		name := "market-lifecycle-" + tenant
		for _, contract := range fm.MarketLifecycleGrant(tenant, "market-lifecycle") {
			res, err := fm.Resource(contract.GetKind())
			if err != nil {
				return name, err
			}
			pending := res.Resource + "/" + name
			obj, err := policy.Resource(res).Namespace(frameworkRelease).Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return pending, nil
			}
			if err != nil {
				return pending, err
			}
			if obj.GetDeletionTimestamp() != nil || !reflect.DeepEqual(obj.Object["spec"], contract.Object["spec"]) ||
				(res.Resource == "httproutes" && !launcher.RouteAccepted(obj, "app-service-api")) {
				return pending, nil
			}
		}
	}
	return "", nil
}

func CheckAppServiceServer(ctx context.Context, client dynamic.Interface) error {
	server := client.Resource(schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1beta3", Resource: "servers"}).Namespace("os-framework")
	obj, err := server.Get(ctx, "app-service-api", metav1.GetOptions{})
	if err != nil {
		return err
	}
	port, _, _ := unstructured.NestedInt64(obj.Object, "spec", "port")
	policy, _, _ := unstructured.NestedString(obj.Object, "spec", "accessPolicy")
	protocol, _, _ := unstructured.NestedString(obj.Object, "spec", "proxyProtocol")
	expressions, _, _ := unstructured.NestedSlice(obj.Object, "spec", "podSelector", "matchExpressions")
	selector, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "podSelector", "matchLabels")
	if obj.GetDeletionTimestamp() != nil || port != 6755 || policy != "deny" || protocol != "HTTP/1" || len(selector) != 2 || len(expressions) != 0 ||
		selector["tier"] != "app-service" || selector["traffic.olares.io/app-service-api-mtls"] != "required" {
		return fmt.Errorf("app-service-api Server does not protect the expected listener")
	}
	return nil
}
