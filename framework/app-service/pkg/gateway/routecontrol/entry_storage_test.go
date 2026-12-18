//go:build accessenvtest

package routecontrol

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"
)

// Exercise the actual release schemas. The fake client cannot detect unknown
// fields dropped on write or defaults that cause continuous reconciles.
func TestPackagedEntryStorage(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true}
	for _, name := range []string{
		"gateways.gateway.networking.k8s.io",
		"httproutes.gateway.networking.k8s.io",
		"httproutefilters.gateway.envoyproxy.io",
		"referencegrants.gateway.networking.k8s.io",
		"securitypolicies.gateway.envoyproxy.io",
		"clienttrafficpolicies.gateway.envoyproxy.io",
	} {
		env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, "../../../../app-gateway/.olares/config/cluster/crds/"+name+".yaml")
	}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	c, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	r, binding := entryFixture()
	for _, name := range []string{r.Namespace, defaultGatewayNS, authNamespace, "os-protected"} {
		require.NoError(t, c.Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}))
	}
	create := func(o *unstructured.Unstructured) *unstructured.Unstructured {
		t.Helper()
		o.SetUID("")
		delete(o.Object, "status")
		require.NoError(t, c.Create(ctx, o, client.FieldValidation(metav1.FieldValidationStrict)))
		got := new(unstructured.Unstructured)
		got.SetGroupVersionKind(o.GroupVersionKind())
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), got))
		return got
	}
	testSettingsEnrollmentRBAC(t, ctx, cfg, create, r.Namespace)
	for i, obj := range gatewayObjects() {
		o := obj.(*unstructured.Unstructured)
		if i == 0 {
			o.Object["spec"].(map[string]any)["gatewayClassName"] = "envoy"
			for _, listener := range create(o).Object["spec"].(map[string]any)["listeners"].([]any) {
				require.True(t, entryRouteScope(listener.(map[string]any)))
			}
			continue
		}
		require.True(t, validEntryClient(create(o), []string{businessSection, authSection}[i-1]))
	}
	binding.GrantUID = create(receiverGrant()).GetUID()
	require.NoError(t, verifyEntryGrant(ctx, c, r.Namespace, binding.GrantUID))
	plan, err := binding.compile(r, time.Now())
	require.NoError(t, err)
	for _, o := range []*unstructured.Unstructured{plan.auth, plan.policy, plan.business} {
		section := businessSection
		if o == plan.auth {
			section = authSection
		}
		input := o.DeepCopy()
		if o == plan.business {
			rule := mustHTTPRouteFirstRule(t, input)
			delete(rule, "backendRefs")
			require.NoError(t, unstructured.SetNestedSlice(input.Object, []any{rule}, "spec", "rules"))
		}
		live := create(input)
		if o == plan.business {
			require.NotContains(t, mustHTTPRouteFirstRule(t, live), "backendRefs")
			ready, err := syncEntry(ctx, c, o, section, false)
			require.NoError(t, err)
			require.False(t, ready)
			require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), live))
		}
		require.Equal(t, o.Object["spec"], live.Object["spec"], o.GetKind())
		ready, err := syncEntry(ctx, c, o, section, false)
		require.NoError(t, err)
		require.False(t, ready, "storage alone must not publish the route")
		version := live.GetResourceVersion()
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), live))
		require.Equal(t, version, live.GetResourceVersion())
	}
	r, binding = settingsFixture()
	settings, err := binding.compile(r, time.Now())
	require.NoError(t, err)
	for _, o := range []*unstructured.Unstructured{settings.auth, settings.policy, settings.business} {
		want := o.DeepCopy()
		got := create(o.DeepCopy())
		require.Equal(t, want.Object["spec"], got.Object["spec"], o.GetKind())
	}
}

func testSettingsEnrollmentRBAC(t *testing.T, ctx context.Context, cfg *rest.Config, create func(*unstructured.Unstructured) *unstructured.Unstructured, tenant string) {
	t.Helper()
	input := map[string]any{"Values": map[string]any{"rootPath": "/data", "userspace": map[string]any{}, "bfl": map[string]any{"username": "alice"}}}
	lookup := meshtest.Lookup(t, meshtest.Entry("beclab/l4-bfl-proxy@sha256:"+strings.Repeat("a", 64)))
	seen := map[string]bool{}
	for _, path := range []string{
		"framework/infisical/.olares/config/cluster/deploy/infisical_deploy.yaml",
		"framework/vault/.olares/config/cluster/deploy/vault_server_deploy.yaml",
		"build/base-package/wizard/config/settings/templates/workload-rbac.yaml",
		"apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml",
	} {
		namespace := authNamespace
		if strings.HasPrefix(path, "apps/") {
			namespace = tenant
		}
		input["Release"] = map[string]any{"Name": "os-framework", "Namespace": namespace}
		source, err := os.ReadFile("../../../../../" + path)
		require.NoError(t, err)
		ch := &chart.Chart{Metadata: &chart.Metadata{Name: "fixture"}, Templates: []*chart.File{{Name: "templates/render.yaml", Data: source}}}
		files, err := engine.RenderWithClientProvider(ch, input, lookup)
		require.NoError(t, err)
		for _, raw := range releaseutil.SplitManifests(files["fixture/templates/render.yaml"]) {
			var obj unstructured.Unstructured
			require.NoError(t, yaml.Unmarshal([]byte(raw), &obj))
			if obj.GetKind() == "Service" && (obj.GetName() == "settings-vault" || obj.GetName() == "settings-secrets") {
				create(&obj)
				continue
			}
			if obj.GetName() != "olares-settings-grants" && obj.GetName() != "settings-deny" {
				continue
			}
			if obj.GetKind() == "HTTPRouteFilter" {
				require.Equal(t, tenant, obj.GetNamespace())
			}
			create(&obj)
			seen[obj.GetKind()] = true
		}
	}
	require.Equal(t, map[string]bool{"Role": true, "RoleBinding": true, "HTTPRouteFilter": true}, seen)
	impersonated := rest.CopyConfig(cfg)
	impersonated.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:os-framework:app-admission"}
	admission, err := client.New(impersonated, client.Options{})
	require.NoError(t, err)
	var ns core.Namespace
	admin, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	require.NoError(t, admin.Get(ctx, client.ObjectKey{Name: tenant}, &ns))
	for _, dst := range settingsTargets {
		var svc core.Service
		require.NoError(t, admin.Get(ctx, client.ObjectKey{Namespace: dst.namespace, Name: dst.service}, &svc))
		require.Equal(t, core.ServiceTypeClusterIP, svc.Spec.Type)
		require.Len(t, svc.Spec.Ports, 1)
		require.Equal(t, dst.port, svc.Spec.Ports[0].Port)
		require.Equal(t, dst.port, svc.Spec.Ports[0].TargetPort.IntVal)
		require.Equal(t, map[string]string{"app": entryReceivers[dst.service].app, "linkerd.io/control-plane-ns": "os-mesh"}, svc.Spec.Selector)
	}
	key := "entry-settings-secrets-" + tenant
	spec := entryServiceGrant(tenant, "settings-secrets")
	enroll := func() (*unstructured.Unstructured, error) {
		return boundReceiverGrant(ctx, admission, &ns, EntryBinding{OwnerUID: "owner"}, "pin", "os-protected", key, spec)
	}
	require.Eventually(t, func() bool { _, err := enroll(); return err == nil }, 5*time.Second, 100*time.Millisecond)
	g, err := enroll()
	require.NoError(t, err)
	require.True(t, apierrors.IsForbidden(admission.Update(ctx, g)))
	require.True(t, apierrors.IsForbidden(admission.Delete(ctx, g)))
}
