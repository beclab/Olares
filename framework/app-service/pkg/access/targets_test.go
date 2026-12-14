package access

import (
	"testing"

	"github.com/stretchr/testify/require"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestDirectReceiverKeepsPermissionsSeparate(t *testing.T) {
	read := HTTPRule{Method: "GET", Path: "/read"}
	p := PolicySpec{Name: "first", ProjectionID: "grant-a", ServerID: "workload-a", RouteMode: RouteModeDirect, ServerPort: 8080, Namespace: "receiver", TargetSelector: map[string]string{"app": "service"}, SourceSANamespace: "one", SourceSAName: "caller", Rules: []HTTPRule{read, {Method: "POST", Path: "/write"}}}
	first, err := directObjects(p)
	require.NoError(t, err)
	p.ProjectionID = "grant-b"
	p.SourceSANamespace = "two"
	p.Rules = []HTTPRule{{Method: "get", Path: "/read", PathType: PathTypeExact}}
	second, err := directObjects(p)
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.Len(t, second, 1)
	require.Equal(t, first[0].route, second[0].route)
	require.Equal(t, first[0].server, second[0].server)
	require.NotEqual(t, first[0].identity, second[0].identity)
	require.NotEqual(t, first[0].authorization.Name, second[0].authorization.Name)
	require.NotEqual(t, first[1].route.Name, second[0].route.Name)
	require.Equal(t, second[0].route.Name, value(second[0].authorization.Object.Object, "spec", "targetRef", "name"))
	p.Rules = append(p.Rules, HTTPRule{Method: "GET", Path: "/", PathType: PathTypePrefix})
	_, err = directObjects(p)
	require.Error(t, err)
	require.False(t, overlaps(read, HTTPRule{Method: "GET", Path: "/rea", PathType: PathTypePrefix}))
	require.True(t, overlaps(read, HTTPRule{Method: "GET", Path: "^/.*$", PathType: PathTypeRegularExpression}))
	require.False(t, overlaps(read, HTTPRule{Method: "POST", Path: "^/.*$", PathType: PathTypeRegularExpression}))
	p.RouteMode = RouteModeViaAppGateway
	_, err = directObjects(p)
	require.Error(t, err)
}

func TestSharedDirectGrantWithdrawal(t *testing.T) {
	ctx := t.Context()
	c, first := bindingFixture(t, RouteModeDirect)
	req := mustObject(t, c, accessGVK("AppAccessRequest"), PolicyNamespace, "request").DeepCopy()
	req.SetUID("other-uid")
	req.SetName("other")
	req.SetResourceVersion("")
	require.NoError(t, c.Create(ctx, req))
	second := first.DeepCopy()
	second.SetUID("other-grant")
	second.SetName("request-other-uid")
	second.SetResourceVersion("")
	require.NoError(t, unstructured.SetNestedStringMap(second.Object, map[string]string{"name": "other", "uid": "other-uid"}, "spec", "binding", "requestRef"))
	require.NoError(t, c.Create(ctx, second))
	binding := func(u *unstructured.Unstructured) boundPolicy {
		b, err := readBinding(u)
		require.NoError(t, err)
		require.NoError(t, b.resolve(ctx, c))
		return b
	}
	a, b := binding(first), binding(second)
	for _, grant := range []*unstructured.Unstructured{first, second} {
		require.NoError(t, ReconcileAccessPolicy(ctx, c, grant, true))
		require.Error(t, ReconcileAccessPolicy(ctx, c, grant, true))
	}
	objects, err := directObjects(a.policy)
	require.NoError(t, err)
	op := objects[0]
	observeRoute(t, c, op.route.Namespace, op.route.Name, "policy.linkerd.io", "Server", op.server.Namespace, op.server.Name, "")
	for _, grant := range []*unstructured.Unstructured{first, second} {
		require.NoError(t, ReconcileAccessPolicy(ctx, c, grant, true))
	}
	require.NoError(t, SyncAccessTransports(ctx, c))
	var list netv1.NetworkPolicyList
	require.NoError(t, c.List(ctx, &list))
	require.Len(t, list.Items, 1)
	for _, owner := range []string{a.policy.ProjectionID, b.policy.ProjectionID} {
		require.Contains(t, list.Items[0].Annotations[contributors], owner)
	}
	revoke := func(u *unstructured.Unstructured) {
		require.NoError(t, unstructured.SetNestedField(u.Object, DesiredRevoked, "spec", "desiredState"))
		require.NoError(t, c.Update(ctx, u))
		require.ErrorContains(t, ReconcileAccessPolicy(ctx, c, u, true), "still has NetworkPolicyList")
		require.NoError(t, SyncAccessTransports(ctx, c))
		require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
		require.True(t, withdrawalConfirmed(u))
	}
	revoke(first)
	assertAccessTransport(t, c, b, true)
	mustAbsent(t, c, op.authorization.Name, op.authorization.Namespace)
	mustObject(t, c, routeGVK, op.route.Namespace, op.route.Name)
	other, err := directObjects(b.policy)
	require.NoError(t, err)
	mustObject(t, c, authorizationGVK, other[0].authorization.Namespace, other[0].authorization.Name)
	revoke(second)
	assertAccessTransport(t, c, b, false)
	_, err = checkDirectTargets(ctx, c, nil)
	require.NoError(t, err)
	gone := &unstructured.Unstructured{}
	gone.SetGroupVersionKind(routeGVK)
	require.True(t, apierrors.IsNotFound(c.Get(ctx, client.ObjectKeyFromObject(op.route.Object), gone)))
	mustObject(t, c, serverGVK, op.server.Namespace, op.server.Name)
}
