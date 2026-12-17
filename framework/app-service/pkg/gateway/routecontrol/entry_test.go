package routecontrol

import (
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func entryFixture() (*srr.SharedRouteRegistry, EntryBinding) {
	r := &srr.SharedRouteRegistry{ObjectMeta: metav1.ObjectMeta{Name: "sys-desktop", Namespace: "user-space-alice", UID: "registry", Generation: 4, Labels: map[string]string{ManagedByLabel: ManagedByValue, "gateway.olares.io/system-plane": "true"}, Annotations: map[string]string{"gateway.olares.io/extauth-user": "alice"}}, Spec: srr.SharedRouteRegistrySpec{RouteMode: "gateway", EntranceClass: "application", HostPatterns: []string{"desktop.alice.example.org", "desktop.alice.olares.local"}, Upstream: srr.UpstreamRef{ServiceName: "edge-desktop", Port: 80}}}
	return r, EntryBinding{Owner: "alice", OwnerUID: "alice-id", Zone: "alice.example.org", NamespaceUID: "ns", ServiceUID: "svc", AuthUID: "auth", GrantUID: "grant", Generation: 4, Until: time.Now().Add(time.Hour)}
}

func TestEntryPlan(t *testing.T) {
	r, b := entryFixture()
	p, err := b.compile(r, time.Now())
	require.NoError(t, err)
	require.Equal(t, "l4-mtls", mustHTTPRouteSectionName(t, p.business))
	require.Equal(t, "l4-authz", mustHTTPRouteSectionName(t, p.auth))
	rule := func(o *unstructured.Unstructured) map[string]any {
		rules, _, _ := unstructured.NestedSlice(o.Object, "spec", "rules")
		require.Len(t, rules, 1)
		return rules[0].(map[string]any)
	}
	require.NotContains(t, rule(p.business), "filters")
	require.Contains(t, rule(p.business)["backendRefs"].([]any)[0], "port")
	require.Equal(t, "edge-desktop", rule(p.business)["backendRefs"].([]any)[0].(map[string]any)["name"])
	require.Equal(t, "authelia-backend", rule(p.auth)["backendRefs"].([]any)[0].(map[string]any)["name"])
	require.Equal(t, int64(9091), rule(p.auth)["backendRefs"].([]any)[0].(map[string]any)["port"])
	require.Equal(t, "/api/verify", rule(p.auth)["matches"].([]any)[0].(map[string]any)["path"].(map[string]any)["value"])
	auth, _, _ := unstructured.NestedMap(p.policy.Object, "spec", "extAuth")
	require.Equal(t, false, auth["failOpen"])
	require.Equal(t, "/api/verify/tenants/alice", auth["http"].(map[string]any)["pathOverride"])
	require.NotContains(t, auth["headersToExtAuth"], "x-bfl-user")
	r.Name = "sys-auth"
	r.Spec.HostPatterns = []string{"auth.alice.example.org"}
	r.Spec.Upstream.ServiceName = "authelia-svc"
	p, err = b.compile(r, time.Now())
	require.NoError(t, err)
	require.Nil(t, p.auth)
	require.Nil(t, p.policy)
	require.Equal(t, "l4-mtls", mustHTTPRouteSectionName(t, p.business))
}

func TestEntryRejectsUnboundRoutes(t *testing.T) {
	for _, edit := range []func(*srr.SharedRouteRegistry, *EntryBinding){
		func(r *srr.SharedRouteRegistry, _ *EntryBinding) { r.Spec.HostPatterns[0] = "desktop.bob.example.org" },
		func(r *srr.SharedRouteRegistry, _ *EntryBinding) { r.Spec.HostPatterns[1] = "*.alice.example.org" },
		func(r *srr.SharedRouteRegistry, _ *EntryBinding) { r.Spec.Upstream.ServiceName = "authelia-svc" },
		func(r *srr.SharedRouteRegistry, _ *EntryBinding) { r.Spec.Upstream.ServiceNamespace = "user-space-bob" },
		func(r *srr.SharedRouteRegistry, _ *EntryBinding) { r.Generation++ },
		func(_ *srr.SharedRouteRegistry, b *EntryBinding) { b.Owner = "bob" },
		func(_ *srr.SharedRouteRegistry, b *EntryBinding) { b.Until = time.Now() },
		func(_ *srr.SharedRouteRegistry, b *EntryBinding) { b.AuthUID = "" },
		func(_ *srr.SharedRouteRegistry, b *EntryBinding) { b.GrantUID = "" },
	} {
		r, b := entryFixture()
		edit(r, &b)
		_, err := b.compile(r, time.Now())
		require.Error(t, err)
	}
}

func TestEntryOwnershipRejectsDualParents(t *testing.T) {
	r, b := entryFixture()
	plan, err := b.compile(r, time.Now())
	require.NoError(t, err)
	enrolled := access.EntryRoutes{r.Name: r.UID}
	for _, o := range []*unstructured.Unstructured{plan.business, plan.auth, plan.policy} {
		require.True(t, enrolled.Owns(o))
		require.False(t, access.EntryRoutes{r.Name: "recreated"}.Owns(o))
	}
	parents, _, _ := unstructured.NestedSlice(plan.business.Object, "spec", "parentRefs")
	parents = append(parents, map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "private"})
	require.NoError(t, unstructured.SetNestedSlice(plan.business.Object, parents, "spec", "parentRefs"))
	require.False(t, enrolled.Owns(plan.business))
}
