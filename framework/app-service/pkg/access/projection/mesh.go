package projection

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

const gatewayGroup = "gateway.networking.k8s.io"

type Grant struct {
	resetRole            string
	application, service string
	addresses            map[string]bool
	Listener             Listener
	Match                access.HTTPMatch
	Namespace, Account   string
}

type routeGroup struct {
	listener             Listener
	service, application string
	match                object
	identities           map[string]object
	bound                map[string]Grant
	tenant               string
}

func (g Grant) canonical() Grant {
	if g.Match.PathType == "Exact" {
		g.Match.PathType = ""
	}
	return g
}

const tenantDevices = "^/vault/trust_device/[a-z0-9]([-a-z0-9]*[a-z0-9])?$"
const tenantMonitoring = "^/kapis/monitoring[.]kubesphere[.]io/v1alpha3/users/[a-z0-9]([-a-z0-9]*[a-z0-9])?$"
const tenantReset = "^/api/reset/[a-z0-9]([-a-z0-9]*[a-z0-9])?/password$"
const marketCancel = "^/app-service/v1/apps/[a-z0-9]([a-z0-9-]*[a-z0-9])?/cancel$"

// Tenant-dependent predicates must participate in the route identity.
// Combining identities before binding the path or header would give one
// tenant every other tenant's route.
func (g Grant) tenant() string {
	if g.Listener.Namespace != "os-framework" {
		return ""
	}
	owner, ok := strings.CutPrefix(g.Namespace, "user-space-")
	if !ok || owner == "" {
		return ""
	}
	app := g.Listener.Selector["app"]
	if g.Match.Path == tenantMonitoring ||
		(app == "authelia-backend" && g.Listener.Port == 9091 && g.Match.Path == tenantReset) ||
		(app == "vault-server" && g.Listener.Port == 3010 && g.Match.Path == tenantDevices) ||
		((app == "appstore" || app == "download") && g.Listener.Port == 8080) ||
		(g.Listener.Selector["tier"] == "backup" && g.Listener.Port == 8082) {
		return owner
	}
	return ""
}

const tenantAnnotation = access.Group + "/route-tenant"

func (g Grant) routeName() string {
	base := objectName("route", []any{g.Listener.name(), g.canonical().Match})
	if g.service != "" {
		return objectName("route", []string{base, "service", g.service, g.application})
	}
	if owner := g.tenant(); owner != "" {
		return tenantRoute(base, owner)
	}
	return base
}

func tenantRoute(base, owner string) string { return objectName("route", []string{base, owner}) }

// Mesh compiles a complete listener inventory and the current grants.
// Authentication is scoped to a single approved route, never to the Server.
func Mesh(listeners []Listener, grants []Grant) ([]unstructured.Unstructured, error) {
	result, err := Servers(listeners)
	if err != nil {
		return nil, err
	}
	known := map[string]Listener{}
	for _, l := range listeners {
		if !l.jwks() {
			known[l.name()] = l
		}
	}
	groups := map[string]*routeGroup{}
	var resets []Grant
	for _, g := range grants {
		l, ok := known[g.Listener.name()]
		if !ok || !maps.Equal(l.Selector, g.Listener.Selector) {
			return nil, fmt.Errorf("unknown grant listener")
		}
		if g.Account == "default" && len(g.addresses) == 0 || len(validation.IsDNS1123Label(g.Namespace)) > 0 || len(validation.IsDNS1123Subdomain(g.Account)) > 0 {
			return nil, fmt.Errorf("invalid workload identity")
		}
		if g.resetRole != "" {
			resets = append(resets, g)
		}
		key := g.routeName()
		if groups[key] == nil {
			kind, value, err := g.Match.GatewayPath()
			if err != nil {
				return nil, err
			}
			match := object{"method": g.Match.Method, "path": object{"type": kind, "value": value}}
			if owner := g.tenant(); owner != "" {
				if len(validation.IsDNS1123Label(owner)) != 0 {
					return nil, fmt.Errorf("invalid tenant")
				}
				switch value {
				case tenantMonitoring:
					match["path"] = object{"type": "Exact", "value": "/kapis/monitoring.kubesphere.io/v1alpha3/users/" + owner}
				case tenantDevices:
					match["path"] = object{"type": "Exact", "value": "/vault/trust_device/" + owner}
				case tenantReset:
					match["path"] = object{"type": "Exact", "value": "/api/reset/" + owner + "/password"}
				default:
					match["headers"] = []any{object{"type": "Exact", "name": "X-Bfl-User", "value": owner}}
				}
			}
			if g.application != "" {
				match["headers"] = []any{object{"type": "Exact", "name": "X-Caller-Appid", "value": g.application}}
			}
			if value == marketCancel && g.Match.Method == "POST" {
				match["queryParams"] = []any{object{"type": "Exact", "name": "type", "value": "operate"}}
			}
			groups[key] = &routeGroup{
				listener: l, service: g.service, application: g.application,
				match: match, tenant: g.tenant(), identities: map[string]object{}, bound: map[string]Grant{},
			}
		}
		if g.Account == "default" {
			groups[key].bound[g.Namespace] = g
			continue
		}
		groups[key].identities[g.Namespace+"/"+g.Account] = object{"kind": "ServiceAccount", "namespace": g.Namespace, "name": g.Account}
	}
	// Administrative resets use the target's exact route. Both desktops
	// must hold the active reset grant on this listener. Authelia still
	// verifies the operator's session, MFA and target role for each call.
	for _, operator := range resets {
		if operator.resetRole != "owner" && operator.resetRole != "admin" {
			continue
		}
		id := operator.Namespace + "/" + operator.Account
		for _, target := range resets {
			if users.CanManageRole(operator.resetRole, target.resetRole) && operator.Listener.name() == target.Listener.name() {
				groups[target.routeName()].identities[id] = groups[operator.routeName()].identities[id]
			}
		}
	}
	// A tenant match wins over the same route without a tenant predicate.
	// Keep the independently authorized platform caller on that match too.
	for _, g := range grants {
		if g.tenant() == "" {
			continue
		}
		shared := g
		switch {
		case g.Match.Path == tenantDevices:
			shared.Namespace, shared.Account = "os-gateway", "app-gateway-proxy"
		case g.Listener.Port == 8080 && (g.Listener.Selector["app"] == "download" || g.Listener.Selector["app"] == "appstore"):
			shared.Namespace, shared.Account = "os-framework", "provider-sa"
		default:
			continue
		}
		id := shared.Namespace + "/" + shared.Account
		if base := groups[shared.routeName()]; base != nil && base.identities[id] != nil {
			groups[g.routeName()].identities[id] = base.identities[id]
		}
	}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		group := groups[key]
		ns := group.listener.Namespace
		parent := object{"group": policyGroup, "kind": "Server", "name": group.listener.name()}
		rule := object{"matches": []any{group.match}}
		spec := object{"parentRefs": []any{parent}, "rules": []any{rule}}
		if group.service != "" {
			// Keep the gateway's verified identity headers on its own hosts.
			host := group.service + "." + ns
			spec["hostnames"] = []any{host, host + ".svc", host + ".svc.cluster.local"}
			rule["filters"] = directFilters(group.application)
		}
		route := resource(gatewayGroup+"/v1", "HTTPRoute", ns, key, spec)
		// Separate policies on one route keep each default identity paired
		// with its own observed Pod IPs. Combining them forms a cross product.
		for _, namespace := range slices.Sorted(maps.Keys(group.bound)) {
			grant := group.bound[namespace]
			name := objectName("instance", []string{key, namespace})
			identity := object{"kind": "ServiceAccount", "namespace": namespace, "name": "default"}
			auth := routeAuthorization(ns, name, key, "MeshTLSAuthentication")
			spec := auth.Object["spec"].(object)
			spec["requiredAuthenticationRefs"] = append(spec["requiredAuthenticationRefs"].([]any), object{"group": policyGroup, "kind": "NetworkAuthentication", "name": name})
			result = append(result,
				resource(policyGroup+"/v1alpha1", "MeshTLSAuthentication", ns, name, object{"identityRefs": []any{identity}}),
				resource(policyGroup+"/v1alpha1", "NetworkAuthentication", ns, name, object{"networks": networksFor(grant.addresses)}), auth)
		}
		if len(group.identities) == 0 {
			result = append(result, route)
			continue
		}
		refs := make([]any, 0, len(group.identities))
		for _, id := range slices.Sorted(maps.Keys(group.identities)) {
			refs = append(refs, group.identities[id])
		}
		authn := resource(policyGroup+"/v1alpha1", "MeshTLSAuthentication", ns, key, object{"identityRefs": refs})
		authz := authorization(ns, key)
		if group.tenant != "" {
			for _, o := range []*unstructured.Unstructured{&route, &authn, &authz} {
				o.SetAnnotations(map[string]string{tenantAnnotation: group.tenant})
			}
		}
		result = append(result, route, authn, authz)
	}
	return result, nil
}

// Direct calls authenticate by mTLS. Only an exact AppID match can keep
// that header. Normalize it to one value even if the client sent duplicates.
func directFilters(application string) []any {
	remove := []any{
		"X-Bfl-User", "X-Caller-User", "X-Olares-User-Assertion", "X-Olares-Caller-Jwt",
		"Remote-User", "Remote-Groups", "Remote-Session-Id", "X-Olares-Client-Auth", "X-Olares-Tenant", "X-Olares-Auth-Tenant",
		"X-HTTP-Method-Override", "X-Method-Override", "X-Original-URL", "X-Rewrite-URL",
	}
	modifier := object{}
	if application == "" {
		remove = append(remove, "X-Caller-Appid")
	} else {
		modifier["set"] = []any{object{"name": "X-Caller-Appid", "value": application}}
	}
	modifier["remove"] = remove
	return []any{object{"type": "RequestHeaderModifier", "requestHeaderModifier": modifier}}
}

func authorization(ns, key string) unstructured.Unstructured {
	return routeAuthorization(ns, key, key, "MeshTLSAuthentication")
}

func routeAuthorization(ns, name, route, kind string) unstructured.Unstructured {
	return resource(policyGroup+"/v1alpha1", "AuthorizationPolicy", ns, name, object{
		"targetRef":                  object{"group": gatewayGroup, "kind": "HTTPRoute", "name": route},
		"requiredAuthenticationRefs": []any{object{"group": policyGroup, "kind": kind, "name": name}},
	})
}

func objectName(prefix string, key any) string {
	// Keys are internal structs containing strings, labels and port numbers.
	raw, err := json.Marshal(key)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("%s-%x", prefix, digest[:12])
}

type meshObjects map[string]*unstructured.Unstructured

func indexMesh(items []unstructured.Unstructured) meshObjects {
	result := meshObjects{}
	for i := range items {
		o := &items[i]
		result[o.GetKind()+"/"+o.GetName()] = o
	}
	return result
}
