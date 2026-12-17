//go:build accessenvtest

package routecontrol

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Exercise the actual release schemas. The fake client cannot detect unknown
// fields dropped on write or defaults that cause continuous reconciles.
func TestPackagedEntryStorage(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true}
	for _, name := range []string{
		"gateways.gateway.networking.k8s.io",
		"httproutes.gateway.networking.k8s.io",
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
	for _, name := range []string{r.Namespace, defaultGatewayNS, authNamespace} {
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
}
