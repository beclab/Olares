package frameworkmesh

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// CheckTenantAuth verifies the receiver and every grant used during activation.
// The reader may be backed by a controller cache or the installer's API client.
func CheckTenantAuth(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) error {
	if !validTenant(tenant) {
		return fmt.Errorf("invalid tenant for Auth activation")
	}
	desired := tenantAuthContracts(tenant)
	desired = append(desired, listener(AuthServer))
	return checkReceiver(AuthServer, desired, read)
}

// Check the actual receiver contract before adding transport to an isolated Pod.
func checkReceiver(parent string, objects []unstructured.Unstructured, read func(kind, name string) (*unstructured.Unstructured, error)) error {
	for _, desired := range objects {
		current, err := read(desired.GetKind(), desired.GetName())
		if err != nil {
			return err
		}
		if current.GetNamespace() != desired.GetNamespace() || current.GetDeletionTimestamp() != nil || !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]) {
			return fmt.Errorf("unexpected %s %s for receiver", desired.GetKind(), desired.GetName())
		}
		if desired.GetKind() == "HTTPRoute" && !ServerRouteAccepted(current, parent, current.GetGeneration() == 1) {
			return fmt.Errorf("Linkerd has not accepted route %s", desired.GetName())
		}
	}
	return nil
}

// DesktopReceivers returns the installed desktop routes whose deny listener,
// accepted HTTP route, identity and authorization all match the platform contract.
func DesktopReceivers(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) (settings, wizardVault, desktopVault bool) {
	if !validTenant(tenant) {
		return false, false, false
	}
	space := "user-space-" + tenant
	for _, e := range rules.FrameworkHTTP("tenant-settings") {
		if e.Name == "settings-apps" {
			objects := routeObjects(apiServer, e.Name+"-"+tenant, []any{httpMatch(e.Method, e.Path, e.PathType, tenant)}, []any{principal("desktop", tenant)})
			settings = checkReceiver(apiServer, append(objects, listener(apiServer)), read) == nil
			break
		}
	}
	rpc := activationVault().Parent
	// Linkerd grants may be revoked independently. Keep transport only for
	// callers still authorized on at least one of the two reviewed routes.
	server := listener(rpc)
	if checkReceiver(rpc, []unstructured.Unstructured{server}, read) != nil {
		return settings, false, false
	}
	checkGrant := func(r systemrules.Route) []string {
		grant := r.Grant + "-" + tenant
		var permitted []string
		for _, key := range r.Sources {
			if src := activationCatalog().Sources[key]; src.Namespace == "tenant" {
				permitted = append(permitted, src.Account)
			}
		}
		identity, err := read("MeshTLSAuthentication", grant)
		if err != nil {
			return nil
		}
		refs, _, _ := unstructured.NestedSlice(identity.Object, "spec", "identityRefs")
		var accounts []map[string]string
		var names []string
		for _, raw := range refs {
			ref, _ := raw.(map[string]any)
			name, _ := ref["name"].(string)
			if !slices.Contains(permitted, name) || slices.Contains(names, name) {
				return nil
			}
			names = append(names, name)
			accounts = append(accounts, map[string]string{"namespace": space, "name": name})
		}
		if len(accounts) == 0 || checkReceiver(rpc, ActivationObjects(rpc, r.MeshName, grant, r.Matches(), accounts, true), read) != nil {
			return nil
		}
		return names
	}
	post := checkGrant(activationVault())
	preflight := checkGrant(activationPreflight())
	wizard, desktop := activationCatalog().Sources["wizard"].Account, activationCatalog().Sources["desktop"].Account
	return settings, slices.Contains(post, wizard) || slices.Contains(preflight, wizard), slices.Contains(post, desktop) || slices.Contains(preflight, desktop)
}

// AcceptedCalls returns only the sources whose exact route, identity and grant
// exist on the expected deny listener and whose route was accepted by Linkerd.
func AcceptedCalls(parent string, read func(kind, name string) (*unstructured.Unstructured, error)) []rules.HTTPCall {
	var accepted []rules.HTTPCall
	for _, call := range rules.ProtectedCalls(parent) {
		objects := append(protectedCall(call), listener(parent))
		ns := rules.Receiver(parent).Enrollment
		if parent == "tapr-http" {
			ns = "os-platform"
		}
		if ns != "" {
			for i := range objects {
				objects[i].SetNamespace(ns)
			}
		}
		if checkReceiver(parent, objects, read) == nil {
			accepted = append(accepted, call)
		}
	}
	return accepted
}

// CheckGatewayVerify requires every business method on the verified session route.
func CheckGatewayVerify(read func(kind, name string) (*unstructured.Unstructured, error)) error {
	verify := AuthVerify()
	required := GatewayVerifyMethods()
	if verify.Path == "" || len(required) == 0 {
		return fmt.Errorf("missing gateway session contract")
	}
	methods := map[string]bool{}
	if err := checkReceiver(AuthServer, []unstructured.Unstructured{listener(AuthServer)}, read); err != nil {
		return err
	}
	for _, c := range rules.ProtectedCalls(AuthServer) {
		if c.Caller != "os-gateway/app-gateway-proxy" || c.PathType != "Exact" || c.Path != verify.Path ||
			!maps.Equal(c.Selector, rules.WorkloadSelector("os-gateway.app-gateway")) {
			continue
		}
		if err := checkReceiver(AuthServer, protectedCall(c), read); err != nil {
			return err
		}
		methods[c.Method] = true
	}
	for _, method := range required {
		if !methods[method] {
			return fmt.Errorf("gateway session check for %s is pending", method)
		}
	}
	return nil
}

// DirectTenantGrants includes the private reset route and each grant on the
// shared login routes. The common routes are reconciled once per receiver.
func DirectTenantGrants(tenant string) ([]unstructured.Unstructured, error) {
	if !validTenant(tenant) {
		return nil, fmt.Errorf("invalid tenant for Auth grants")
	}
	return slices.DeleteFunc(tenantAuthContracts(tenant), func(o unstructured.Unstructured) bool {
		return o.GetKind() == "HTTPRoute" && o.GetName() != "auth-reset-"+tenant
	}), nil
}

func tenantAuthContracts(tenant string) []unstructured.Unstructured {
	var contracts []unstructured.Unstructured
	space := "user-space-" + tenant
	for _, rule := range rules.TenantAuth(tenant) {
		name := rule.Name + "-" + tenant
		if rule.Name == "auth-reset-"+tenant {
			name = rule.Name
		}
		refs := make([]any, 0, len(rule.Callers))
		for _, sa := range rule.Callers {
			refs = append(refs, serviceAccount(space, sa))
		}
		objects := routeObjects(AuthServer, rule.Name, []any{httpMatch(rule.Method, rule.Path, "Exact", "")}, refs)
		objects[1].SetName(name)
		objects[2].SetName(name)
		objects[2].Object["spec"].(map[string]any)["requiredAuthenticationRefs"].([]any)[0].(map[string]any)["name"] = name
		contracts = append(contracts, objects...)
	}
	return contracts
}

// ServerRouteAccepted checks the Linkerd controller, receiver namespace and
// generation of a route. Callers explicitly opt in to older status objects
// that omit observedGeneration when their readiness contract allows them.
func ServerRouteAccepted(route *unstructured.Unstructured, name string, allowMissingGeneration bool) bool {
	if route.GetDeletionTimestamp() != nil {
		return false
	}

	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	return slices.ContainsFunc(parents, func(item any) bool {
		parent, _ := item.(map[string]any)
		ref, _, _ := unstructured.NestedMap(parent, "parentRef")
		if parent["controllerName"] != "linkerd.io/policy-controller" || ref["group"] != policyGroup || ref["kind"] != "Server" || ref["name"] != name || (ref["namespace"] != nil && ref["namespace"] != route.GetNamespace()) {
			return false
		}
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		return slices.ContainsFunc(conditions, func(raw any) bool {
			condition, _ := raw.(map[string]any)
			return condition["type"] == "Accepted" && condition["status"] == "True" && (condition["observedGeneration"] == route.GetGeneration() || condition["observedGeneration"] == nil && allowMissingGeneration)
		})
	})
}
