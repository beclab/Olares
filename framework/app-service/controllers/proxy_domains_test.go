package controllers

import (
	"encoding/json"
	"testing"

	apps "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestProxyDomainsTenantIsolation(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, apps.AddToScheme(scheme))
	require.NoError(t, iam.AddToScheme(scheme))
	u := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "user", Annotations: map[string]string{proxyTypeAnnotation: "frp"}}}
	original := "{\"entry\":{\"reverse_proxy_type\":\"public\",\"third_party_domain\":\"custom.example\",\"cname_status\":\"done\"}}"
	app := func(name, owner string) *apps.Application {
		a := &apps.Application{ObjectMeta: metav1.ObjectMeta{Name: name}}
		a.Spec.Owner = owner
		a.Spec.Settings = map[string]string{"customDomain": original}
		return a
	}
	own, other, shared, same := app("owned", "alice"), app("other", "bob"), app("shared", "bob"), app("same", "alice")
	shared.Labels = map[string]string{apps.AppSharedLabel: apps.AppSharedTrue}
	shared.Spec.UserSettings = map[string]map[string]string{"alice": {"customDomain": original}, "bob": {"customDomain": original}}
	same.Spec.Settings["customDomain"] = "{\"entry\":{\"third_level_domain\":\"docs\"}}"
	c := fake.NewClientBuilder().WithScheme(scheme).WithIndex(&apps.Application{}, domainTenantIndex, domainTenants).WithObjects(own, other, shared, u, same).Build()
	r := &UserController{Client: c}
	run := func() {
		_, err := r.syncProxyDomains(t.Context(), reconcile.Request{NamespacedName: client.ObjectKey{Name: u.Name}})
		require.NoError(t, err)
	}
	read := func(obj *apps.Application) {
		require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(obj), obj))
	}
	run()
	for _, a := range []*apps.Application{own, other, shared, same} {
		read(a)
	}
	require.Equal(t, original, other.Spec.Settings["customDomain"])
	require.Equal(t, original, shared.Spec.Settings["customDomain"])
	require.Equal(t, original, shared.Spec.UserSettings["bob"]["customDomain"])
	require.NotContains(t, same.Spec.Settings["customDomain"], "pending")
	for _, value := range []string{own.Spec.Settings["customDomain"], shared.Spec.UserSettings["alice"]["customDomain"]} {
		var domain map[string]map[string]string
		require.NoError(t, json.Unmarshal([]byte(value), &domain))
		require.Equal(t, map[string]string{"reverse_proxy_type": "frp", "cname_status": "pending", "third_party_domain": "custom.example"}, domain["entry"])
	}
	malformed := app("malformed", "alice")
	malformed.Spec.Settings["customDomain"] = "{"
	require.NoError(t, c.Create(t.Context(), malformed))
	plain := app("plain", "alice")
	plain.Spec.Settings = nil
	require.Empty(t, domainTenants(plain))
	ver := shared.ResourceVersion
	run()
	read(shared)
	require.Equal(t, ver, shared.ResourceVersion)
	u.Annotations[proxyTypeAnnotation] = "unknown"
	require.NoError(t, c.Update(t.Context(), u))
	run()
	read(shared)
	require.Equal(t, ver, shared.ResourceVersion)
	u.Annotations[proxyTypeAnnotation] = "cloudflare"
	require.NoError(t, c.Update(t.Context(), u))
	run()
	read(shared)
	require.Contains(t, shared.Spec.UserSettings["alice"]["customDomain"], "cloudflare")
	require.Equal(t, original, shared.Spec.UserSettings["bob"]["customDomain"])
	read(malformed)
	require.Equal(t, "{", malformed.Spec.Settings["customDomain"])
	require.NoError(t, c.Delete(t.Context(), u))
	run()
	read(shared)
	require.Equal(t, original, shared.Spec.UserSettings["bob"]["customDomain"])
}
