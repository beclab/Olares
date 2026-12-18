package mesh

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestSharedCallerEnrollmentDoesNotGrantNamespaceAccess(t *testing.T) {
	const inbound = "config.linkerd.io/default-inbound-policy"
	ctx := t.Context()
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "shared", Labels: map[string]string{security.NamespaceSharedLabel: "true"}}}
	SecureSharedNamespace(ns)
	require.Equal(t, "all-authenticated", ns.Annotations[inbound])
	ns.Annotations[inbound] = "deny"
	SecureSharedNamespace(ns)
	require.Equal(t, "deny", ns.Annotations[inbound])
	caller := &apps.StatefulSet{ObjectMeta: meta.ObjectMeta{Name: "client", Namespace: ns.Name, Labels: map[string]string{constants.ApplicationNameLabel: "client"}}}
	other := caller.DeepCopy()
	other.Namespace = "other"
	k := fake.NewClientBuilder().WithObjects(ns, caller, other).Build()
	for _, enabled := range []bool{true, true, false, false} {
		require.NoError(t, EnsureCallerNamespaceMeshAccess(ctx, k, ns.Name, enabled))
		require.NoError(t, EnsureCallerWorkloadLinkerdInject(ctx, k, ns.Name, "client", enabled))
		var current core.Namespace
		require.NoError(t, k.Get(ctx, client.ObjectKeyFromObject(ns), &current))
		require.Equal(t, enabled, current.Labels[security.NamespaceInClusterCallerLabel] == "true")
		require.Equal(t, "enabled", current.Annotations[LinkerdInjectAnnotation])
		require.Equal(t, "deny", current.Annotations[inbound])
		for _, obj := range []*apps.StatefulSet{caller, other} {
			var live apps.StatefulSet
			require.NoError(t, k.Get(ctx, client.ObjectKeyFromObject(obj), &live))
			ann := live.Spec.Template.Annotations
			require.Equal(t, enabled && obj == caller, ann[LinkerdInjectAnnotation] == "enabled")
			require.Equal(t, enabled && obj == caller, ann[CallerLinkerdInjectManagedAnnotation] == "managed")
		}
		var rules net.NetworkPolicyList
		require.NoError(t, k.List(ctx, &rules))
		require.Empty(t, rules.Items)
	}
}

func TestSharedCallerRequiresHealthyControlPlaneAfterRestart(t *testing.T) {
	ctx := t.Context()
	k := linkerdReadyClient()
	deps := k.AppsV1().Deployments(linkerdNamespace)
	for _, name := range append([]string{linkerdPKIGuardianDeploy}, linkerdControlPlaneDeployments...) {
		d, err := deps.Get(ctx, name, meta.GetOptions{})
		require.NoError(t, err)
		for _, ready := range []int32{0, 1} {
			d.Status.ReadyReplicas = ready
			d, err = deps.UpdateStatus(ctx, d, meta.UpdateOptions{})
			require.NoError(t, err)
			require.Equal(t, ready == 1, ShouldSkipOesForSharedCaller(ctx, k, true, false, false), name)
		}
	}
}

func TestGatewayCleanupPreservesSharedJWTAndRoute(t *testing.T) {
	ctx := t.Context()
	kinds := map[schema.GroupVersionResource]string{
		envoySecurityPolicyGVR: "SecurityPolicyList", envoyExtensionPolicyGVR: "EnvoyExtensionPolicyList", httpRouteGVRForGC: "HTTPRouteList",
	}
	k := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds)
	for _, item := range []struct {
		gvr    schema.GroupVersionResource
		name   string
		legacy bool
	}{
		{envoySecurityPolicyGVR, "shared-jwt-authn", true},
		{envoySecurityPolicyGVR, "old-entrance", true},
		{envoyExtensionPolicyGVR, "old-entrance-cookie", false},
		{httpRouteGVRForGC, "old-probe-bypass", false},
		{httpRouteGVRForGC, "shared", false},
	} {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(item.gvr.GroupVersion().WithKind(strings.TrimSuffix(kinds[item.gvr], "List")))
		obj.SetName(item.name)
		obj.SetNamespace("os-gateway")
		if item.legacy {
			obj.SetLabels(map[string]string{AuthKindLabel: AuthKindEntranceExtAuth})
		}
		_, err := k.Resource(item.gvr).Namespace("os-gateway").Create(ctx, obj, meta.CreateOptions{})
		require.NoError(t, err)
	}
	n, err := CountEntranceEGPEPLeftovers(ctx, k)
	require.NoError(t, err)
	require.Equal(t, 3, n)
	for i := 0; i < 2; i++ {
		ok, _, err := EnsureNoEntranceEGPEP(ctx, k)
		require.NoError(t, err)
		require.True(t, ok)
		for gvr, name := range map[schema.GroupVersionResource]string{envoySecurityPolicyGVR: "shared-jwt-authn", httpRouteGVRForGC: "shared"} {
			_, err = k.Resource(gvr).Namespace("os-gateway").Get(ctx, name, meta.GetOptions{})
			require.NoError(t, err)
		}
	}
}

func TestGatewayDoesNotCutOverOnCorruptedReadiness(t *testing.T) {
	t.Setenv("OLARES_DEENVY_STEADY_READY", "")
	t.Setenv("OLARES_L4_EDGE_PEP_READY", "")
	ctx := t.Context()
	k := linkerdReadyClient()
	require.True(t, IsControlPlaneReady(ctx, k))
	cms := k.CoreV1().ConfigMaps(SteadyGateNamespace)
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: SteadyGateConfigMap, Namespace: SteadyGateNamespace}, Data: map[string]string{"phase": "Ready", "state": "{"}}
	_, err := cms.Create(ctx, cm, meta.CreateOptions{})
	require.NoError(t, err)
	require.False(t, CanRemoveOES(ctx, k, true, true, true))
	require.False(t, IsL4EdgePEPReady(ctx, k))
	require.NoError(t, StoreSteadyGate(ctx, k, &SteadyGateState{Phase: SteadyGateReadyPhase, Conditions: map[string]bool{ConditionL4ProxyReady: true}}))
	require.True(t, CanRemoveOES(ctx, k, true, true, true))
	require.True(t, IsL4EdgePEPReady(ctx, k))
}

func TestCallerEnrollmentRetriesAfterWriteFailure(t *testing.T) {
	ctx := t.Context()
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "reports"}}
	dep := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: "reports", Namespace: ns.Name, Labels: map[string]string{constants.ApplicationNameLabel: "reports"}}}
	store := fake.NewClientBuilder().WithObjects(ns, dep).Build()
	failure := errors.New("unavailable API")
	unreadable := interceptor.NewClient(store, interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error { return failure },
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return failure
		},
	})
	require.ErrorIs(t, EnsureCallerNamespaceMeshAccess(ctx, unreadable, ns.Name, true), failure)
	require.ErrorIs(t, EnsureCallerWorkloadLinkerdInject(ctx, unreadable, ns.Name, dep.Name, true), failure)
	blocked := interceptor.NewClient(store, interceptor.Funcs{
		Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error { return failure },
	})
	require.ErrorIs(t, EnsureCallerNamespaceMeshAccess(ctx, blocked, ns.Name, true), failure)
	require.ErrorIs(t, EnsureCallerWorkloadLinkerdInject(ctx, blocked, ns.Name, dep.Name, true), failure)
	for _, retry := range []bool{false, true} {
		if retry {
			require.NoError(t, EnsureCallerNamespaceMeshAccess(ctx, store, ns.Name, true))
			require.NoError(t, EnsureCallerWorkloadLinkerdInject(ctx, store, ns.Name, dep.Name, true))
		}
		var actual core.Namespace
		var live apps.Deployment
		require.NoError(t, store.Get(ctx, client.ObjectKeyFromObject(ns), &actual))
		require.NoError(t, store.Get(ctx, client.ObjectKeyFromObject(dep), &live))
		require.Equal(t, retry, actual.Labels[security.NamespaceInClusterCallerLabel] == "true")
		require.Equal(t, retry, live.Spec.Template.Annotations[LinkerdInjectAnnotation] == "enabled")
		require.NotContains(t, actual.Annotations, LinkerdInjectAnnotation)
	}
}
