package routecontrol

import (
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestDirectDesktopPublishesOnlyWithCurrentGatewaySessionGrants(t *testing.T) {
	ctx := t.Context()
	r := desktopEntrance()
	r.Spec.RouteMode = srrv1alpha1.RouteModeGateway
	r.Spec.Upstream.ServiceName = "edge-desktop"
	backend := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "edge-desktop", Namespace: r.Namespace}, Spec: core.ServiceSpec{Ports: []core.ServicePort{{Port: 80}}}}
	objs := append(meshedServiceObjects(backend), r,
		&core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "zone-ssl-config", Namespace: r.Namespace}, Data: map[string]string{"zone": "alice.example.org"}},
		&core.Service{ObjectMeta: meta.ObjectMeta{Name: "authelia-backend-svc", Namespace: r.Namespace}, Spec: core.ServiceSpec{Type: core.ServiceTypeExternalName, ExternalName: "authelia-backend.os-framework.svc.cluster.local"}},
	)
	auth := &core.Service{ObjectMeta: meta.ObjectMeta{Name: AutheliaBackendServiceName, Namespace: frameworkmesh.Namespace}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": AutheliaBackendServiceName}, Ports: []core.ServicePort{{Port: 9091, TargetPort: intstr.FromInt32(9091), Protocol: core.ProtocolTCP}}}}
	endpoints := meshedServiceObjects(auth)
	pod := endpoints[1].(*core.Pod)
	pod.Spec.ServiceAccountName = AutheliaBackendServiceName
	pod.Labels["traffic.olares.io/auth-backend-http"] = "strict"
	pod.Annotations[mesh.LinkerdDefaultInboundPolicyAnnotation] = "deny"
	pod.Spec.Containers[0].Env[0].Value = "deny"
	objs = append(objs, endpoints...)
	inventory := frameworkmesh.Framework{DirectAuth: true, Phase: frameworkmesh.Prepared, Tenants: []frameworkmesh.Tenant{{Name: "alice"}}}
	grants, err := inventory.Objects()
	require.NoError(t, err)
	var wanted *unstructured.Unstructured
	for i := range grants {
		g := &grants[i]
		if g.GetKind() == "HTTPRoute" {
			parents, _, _ := unstructured.NestedSlice(g.Object, "spec", "parentRefs")
			g.Object["status"] = map[string]any{"parents": []any{map[string]any{"parentRef": parents[0], "controllerName": "linkerd.io/policy-controller", "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(0)}}}}}
		}
		if g.GetKind() == "AuthorizationPolicy" && g.GetName() == "entry-session-get" {
			wanted = g.DeepCopy()
		}
		objs = append(objs, g)
	}
	require.NotNil(t, wanted)
	for _, p := range catalog.MeshPolicies(frameworkmesh.Namespace, grants) {
		if p.Name == "auth-backend-http-mesh" {
			p.Name = catalog.Prefix + p.Name
			objs = append(objs, p.DeepCopy())
		}
	}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(objs...).Build()
	check := func(want bool) {
		t.Helper()
		res, err := reconcileRouteFixture(ctx, c, GatewayRef{}, r)
		require.NoError(t, err)
		require.Equal(t, want, res.HTTPRouteName == r.Name, "%+v", res)
		for _, name := range []string{r.Name, r.Name + ".l4-authz"} {
			o := &unstructured.Unstructured{}
			o.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
			err = c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: name}, o)
			if !want {
				require.True(t, apierrors.IsNotFound(err))
				continue
			}
			require.NoError(t, err)
			if name != r.Name {
				rules, _, _ := unstructured.NestedSlice(o.Object, "spec", "rules")
				refs, _, _ := unstructured.NestedSlice(rules[0].(map[string]any), "backendRefs")
				ref := refs[0].(map[string]any)
				require.Equal(t, "os-framework", ref["namespace"])
				require.Equal(t, "authelia-backend", ref["name"])
				require.Equal(t, int64(9091), ref["port"])
			}
		}
		if want {
			policy := &unstructured.Unstructured{}
			policy.SetGroupVersionKind(securityPolicyGVK)
			require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: securityPolicyName(r)}, policy))
			refs, _, _ := unstructured.NestedSlice(policy.Object, "spec", "extAuth", "http", "backendRefs")
			require.Equal(t, "os-framework", refs[0].(map[string]any)["namespace"])
			grant := &unstructured.Unstructured{}
			grant.SetGroupVersionKind(referenceGrantGVK)
			require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: autheliaReferenceGrantName(r)}, grant))
		}
	}
	check(true)
	setAccount := func(sa string) {
		current := &core.Pod{}
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(pod), current))
		current.Spec.ServiceAccountName = sa
		require.NoError(t, c.Update(ctx, current))
	}
	setAccount("os-internal")
	check(false)
	setAccount(AutheliaBackendServiceName)
	check(true)
	require.NoError(t, c.Delete(ctx, wanted))
	check(false)
	wanted.SetResourceVersion("")
	require.NoError(t, c.Create(ctx, wanted))
	check(true)
}
