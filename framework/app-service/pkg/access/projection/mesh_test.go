package projection

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestRouteScopes(t *testing.T) {
	listeners := []Listener{apiListener()}
	a := Grant{Listener: apiListener(), Match: access.HTTPMatch{Method: "GET", Path: "/app-service/v1/systemenvs"}, Namespace: "user-space-alice", Account: "system-frontend"}
	b := a
	b.Namespace = "user-space-bob"
	compile := func(grants ...Grant) []unstructured.Unstructured {
		t.Helper()
		objects, err := Mesh(listeners, grants)
		require.NoError(t, err)
		return objects
	}
	both := compile(b, a, b)
	require.Len(t, both, 4)
	require.Equal(t, compile(a, b), both)
	require.Equal(t, object{"parentRefs": []any{object{"group": policyGroup, "kind": "Server", "name": both[0].GetName()}}, "rules": []any{object{"matches": []any{object{"method": "GET", "path": object{"type": "Exact", "value": "/app-service/v1/systemenvs"}}}}}}, both[1].Object["spec"])
	target, _, err := unstructured.NestedStringMap(both[3].Object, "spec", "targetRef")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"group": gatewayGroup, "kind": "HTTPRoute", "name": both[1].GetName()}, target)
	one := compile(a)
	require.Equal(t, object{"identityRefs": []any{object{"kind": "ServiceAccount", "namespace": a.Namespace, "name": a.Account}}}, one[2].Object["spec"])
	require.Equal(t, both[:1], compile())
	b.Match.Method = "PUT"
	split := compile(a, b)
	require.Len(t, split, 7)
	for _, idx := range []int{2, 5} {
		refs, _, err := unstructured.NestedSlice(split[idx].Object, "spec", "identityRefs")
		require.NoError(t, err)
		require.Len(t, refs, 1)
	}
	for _, change := range []func(*Grant){
		func(g *Grant) { g.Listener.Port = 8444 },
		func(g *Grant) { g.Account = "*" },
		func(g *Grant) { g.Match.Method = "*" },
		func(g *Grant) { g.Match.Method = "PROPFIND" },
		func(g *Grant) { g.Match.Method = "CONNECT" },
		func(g *Grant) { g.Match.Path = "/env/.*" },
	} {
		bad := a
		change(&bad)
		got, err := Mesh(listeners, []Grant{a, bad})
		require.Error(t, err)
		require.Empty(t, got)
	}
}

func TestPathTypesDoNotMergeIdentities(t *testing.T) {
	l := apiListener()
	a := Grant{Listener: l, Match: access.HTTPMatch{Method: "GET", Path: "/items"}, Namespace: "user-space-alice", Account: "client"}
	b := a
	b.Namespace = "user-space-bob"
	b.Match.PathType = "PathPrefix"
	require.Equal(t, objectName("route", []any{l.name(), struct{ Method, Path string }{"GET", "/items"}}), a.routeName())
	require.NotEqual(t, a.routeName(), b.routeName())
	explicit := a
	explicit.Match.PathType = "Exact"
	require.Equal(t, a.routeName(), explicit.routeName())
	c := a
	c.Namespace = "user-space-carol"
	c.Match = access.HTTPMatch{Method: "GET", PathType: "RegularExpression", Path: "^/items/[a-z0-9-]+/status$"}
	options := a
	options.Namespace = "user-space-dave"
	options.Match.Method = "OPTIONS"
	require.NotEqual(t, a.routeName(), options.routeName())
	out, err := Mesh([]Listener{l}, []Grant{a, explicit, b, c, options})
	require.NoError(t, err)
	require.Len(t, out, 13)
	idx := indexMesh(out)
	for _, tc := range []struct {
		g    Grant
		kind string
	}{{a, "Exact"}, {b, "PathPrefix"}, {c, "RegularExpression"}, {options, "Exact"}} {
		key := tc.g.routeName()
		rules, _, _ := unstructured.NestedSlice(idx["HTTPRoute/"+key].Object, "spec", "rules")
		require.Equal(t, []any{object{"matches": []any{object{"method": tc.g.Match.Method, "path": object{"type": tc.kind, "value": tc.g.Match.Path}}}}}, rules)
		refs, _, _ := unstructured.NestedSlice(idx["MeshTLSAuthentication/"+key].Object, "spec", "identityRefs")
		require.Equal(t, []any{object{"kind": "ServiceAccount", "namespace": tc.g.Namespace, "name": "client"}}, refs)
	}
}
