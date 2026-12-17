package projection

import (
	"fmt"
	"maps"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

const gatewayGroup = "gateway.networking.k8s.io"

type Grant struct {
	Listener           Listener
	Match              access.HTTPMatch
	Namespace, Account string
}

type routeGroup struct {
	listener   Listener
	match      object
	identities map[string]object
}

func (g Grant) canonical() Grant {
	if g.Match.PathType == "Exact" {
		g.Match.PathType = ""
	}
	return g
}
func (g Grant) routeName() string {
	return objectName("route", []any{g.Listener.name(), g.canonical().Match})
}

// Mesh compiles a complete listener inventory and the current grants.
// Authentication is scoped to a single approved route, never to the Server.
func Mesh(listeners []Listener, grants []Grant) ([]unstructured.Unstructured, error) {
	result, err := Servers(listeners)
	if err != nil {
		return nil, err
	}
	known := map[string]Listener{}
	for _, l := range listeners {
		known[l.name()] = l
	}
	groups := map[string]*routeGroup{}
	for _, g := range grants {
		l, ok := known[g.Listener.name()]
		if !ok || !maps.Equal(l.Selector, g.Listener.Selector) {
			return nil, fmt.Errorf("unknown grant listener")
		}
		if len(validation.IsDNS1123Label(g.Namespace)) > 0 || len(validation.IsDNS1123Subdomain(g.Account)) > 0 {
			return nil, fmt.Errorf("invalid workload identity")
		}
		key := g.routeName()
		if groups[key] == nil {
			kind, value, err := g.Match.GatewayPath()
			if err != nil {
				return nil, err
			}
			match := object{"method": g.Match.Method, "path": object{"type": kind, "value": value}}
			groups[key] = &routeGroup{l, match, map[string]object{}}
		}
		groups[key].identities[g.Namespace+"/"+g.Account] = object{"kind": "ServiceAccount", "namespace": g.Namespace, "name": g.Account}
	}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		group := groups[key]
		ns := group.listener.Namespace
		parent := object{"group": policyGroup, "kind": "Server", "name": group.listener.name()}
		route := resource(gatewayGroup+"/v1", "HTTPRoute", ns, key, object{"parentRefs": []any{parent}, "rules": []any{object{"matches": []any{group.match}}}})
		refs := make([]any, 0, len(group.identities))
		for _, id := range slices.Sorted(maps.Keys(group.identities)) {
			refs = append(refs, group.identities[id])
		}
		authn := resource(policyGroup+"/v1alpha1", "MeshTLSAuthentication", ns, key, object{"identityRefs": refs})
		authz := resource(policyGroup+"/v1alpha1", "AuthorizationPolicy", ns, key, object{
			"targetRef":                  object{"group": gatewayGroup, "kind": "HTTPRoute", "name": key},
			"requiredAuthenticationRefs": []any{object{"group": policyGroup, "kind": "MeshTLSAuthentication", "name": key}},
		})
		result = append(result, route, authn, authz)
	}
	return result, nil
}
