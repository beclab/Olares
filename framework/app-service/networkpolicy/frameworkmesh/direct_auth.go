package frameworkmesh

import (
	"fmt"
	"reflect"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// CheckTenantAuth verifies the receiver and every grant used during activation.
// The reader may be backed by a controller cache or the installer's API client.
func CheckTenantAuth(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) error {
	if !validTenant(tenant) {
		return fmt.Errorf("invalid tenant for Auth activation")
	}
	desired := tenantAuthContracts(tenant)
	desired = append(desired, server(AuthServer, 9091, map[string]any{"app": "authelia-backend"}))
	return checkReceiver(AuthServer, desired, read)
}

// Check the actual receiver contract before adding transport to an isolated Pod.
func checkReceiver(parent string, objects []unstructured.Unstructured, read func(kind, name string) (*unstructured.Unstructured, error)) error {
	for _, desired := range objects {
		current, err := read(desired.GetKind(), desired.GetName())
		if err != nil {
			return err
		}
		if current.GetNamespace() != Namespace || current.GetDeletionTimestamp() != nil || !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]) {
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
	settingsID := "settings-apps-" + tenant
	objects := routeObjects(apiServer, settingsID, []any{httpMatch("GET", apiPath+"/apps", "Exact", tenant)}, []any{serviceAccount(space, "system-frontend")})
	objects = append(objects, server(apiServer, 6755, map[string]any{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"}))
	settings = checkReceiver(apiServer, objects, read) == nil
	const rpc = "vault-public-rpc"
	// Linkerd grants may be revoked independently. Keep transport only for
	// callers still authorized on at least one of the two reviewed routes.
	server := server(rpc, 3000, map[string]any{"app": "vault-server"})
	if checkReceiver(rpc, []unstructured.Unstructured{server}, read) != nil {
		return settings, false, false
	}
	checkGrant := func(route, grant, method string, permitted []string) []string {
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
		matches := []any{httpMatch(method, "/server", "Exact", ""), httpMatch(method, "/server/", "Exact", "")}
		if len(accounts) == 0 || checkReceiver(rpc, ActivationObjects(rpc, route, grant, matches, accounts, true), read) != nil {
			return nil
		}
		return names
	}
	post := checkGrant(rpc, "vault-rpc-"+tenant, "POST", []string{"bfl-wizard", "system-frontend"})
	preflight := checkGrant(rpc+"-preflight", "vault-preflight-"+tenant, "OPTIONS", []string{"bfl-wizard"})
	return settings, slices.Contains(post, "bfl-wizard") || len(preflight) != 0, slices.Contains(post, "system-frontend")
}

// AuthPlatformCallers checks the two platform-only grants on the login listener.
func AuthPlatformCallers(read func(kind, name string) (*unstructured.Unstructured, error)) (vault, provider bool) {
	contracts := tenantAuthListeners()
	for _, name := range []string{"auth-vault-verify", "auth-cli-password"} {
		objects := []unstructured.Unstructured{contracts[0]}
		for _, o := range contracts {
			if o.GetName() == name {
				objects = append(objects, o)
			}
		}
		ok := len(objects) == 4 && checkReceiver(AuthServer, objects, read) == nil
		if name == "auth-vault-verify" {
			vault = ok
		} else {
			provider = ok
		}
	}
	return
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
	for _, rule := range []struct {
		name, method, path string
		accounts           []string
	}{
		{"auth-frontend-state", "GET", "/api/state", []string{"bfl-login"}},
		{"auth-frontend-firstfactor", "POST", "/api/firstfactor", []string{"bfl-login", "bfl-wizard", "system-frontend"}},
		{"auth-frontend-totp", "POST", "/api/secondfactor/totp", []string{"bfl-login", "bfl-wizard"}},
		{"auth-frontend-refresh", "POST", "/api/refresh", []string{"bfl-login", "bfl-wizard", "system-frontend"}},
		{"auth-frontend-logout", "POST", "/api/logout", []string{"bfl-login"}},
		{"auth-reset-" + tenant, "POST", "/api/reset/" + tenant + "/password", []string{"bytetrade-controller", "system-frontend"}},
	} {
		name := rule.name + "-" + tenant
		if rule.name == "auth-reset-"+tenant {
			name = rule.name
		}
		refs := make([]any, 0, len(rule.accounts))
		for _, sa := range rule.accounts {
			refs = append(refs, serviceAccount(space, sa))
		}
		objects := routeObjects(AuthServer, rule.name, []any{httpMatch(rule.method, rule.path, "Exact", "")}, refs)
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
