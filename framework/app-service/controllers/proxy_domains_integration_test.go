//go:build accessenvtest

package controllers

import (
	"context"
	"testing"
	"time"

	apps "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func TestProxyDomainsInformer(t *testing.T) {
	env := envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true, CRDDirectoryPaths: []string{
		"../.olares/config/cluster/crds/app.bytetrade.io_applications.yaml",
		"../../../cli/pkg/kubesphere/plugins/files/build/ks-core-config/crds/iam.kubesphere.io_users.yaml",
	}}
	cfg, err := env.Start()
	require.NoError(t, err)
	defer func() { require.NoError(t, env.Stop()) }()
	require.Contains(t, cfg.Host, "https://127.0.0.1:")
	scheme := runtime.NewScheme()
	require.NoError(t, apps.AddToScheme(scheme))
	require.NoError(t, iam.AddToScheme(scheme))
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme, Metrics: metrics.Options{BindAddress: "0"}, HealthProbeBindAddress: "0"})
	require.NoError(t, err)
	r := &UserController{Client: mgr.GetClient()}
	require.NoError(t, r.watchProxyDomains(mgr))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(8 * time.Second):
			t.Fatal("manager failed to stop")
		}
	}()
	require.True(t, mgr.GetCache().WaitForCacheSync(ctx))
	direct, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	initial := "{\"site\":{\"third_party_domain\":\"docs.example\",\"reverse_proxy_type\":\"public\",\"cname_status\":\"done\"}}"
	app := &apps.Application{ObjectMeta: metav1.ObjectMeta{Name: "shared", Labels: map[string]string{apps.AppSharedLabel: apps.AppSharedTrue}}}
	app.Spec.Appid, app.Spec.Name, app.Spec.Owner = "shared", "shared", "bob"
	app.Spec.UserSettings = map[string]map[string]string{"alice": {"customDomain": initial}, "bob": {"customDomain": initial}}
	require.NoError(t, direct.Create(ctx, app))
	require.Eventually(t, func() bool {
		var indexed apps.ApplicationList
		return r.List(ctx, &indexed, client.MatchingFields{domainTenantIndex: "alice"}) == nil && len(indexed.Items) == 1
	}, 5*time.Second, 50*time.Millisecond)
	u := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{proxyTypeAnnotation: "frp"}}}
	u.Spec.Email = "alice@example.test"
	require.NoError(t, direct.Create(ctx, u))
	check := func(mode string) {
		require.Eventually(t, func() bool {
			if direct.Get(ctx, client.ObjectKeyFromObject(app), app) != nil {
				return false
			}
			return app.Spec.UserSettings["alice"]["customDomain"] == "{\"site\":{\"cname_status\":\"pending\",\"reverse_proxy_type\":\""+mode+"\",\"third_party_domain\":\"docs.example\"}}"
		}, 5*time.Second, 50*time.Millisecond)
		require.Equal(t, initial, app.Spec.UserSettings["bob"]["customDomain"])
	}
	check("frp")
	u.Annotations[proxyTypeAnnotation] = "cloudflare"
	require.NoError(t, direct.Update(ctx, u))
	check("cloudflare")
	require.NoError(t, direct.Delete(ctx, u))
}
