package routecontrol

import (
	"context"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestTransportRejectsReservedProxyPortsAndInvalidService(t *testing.T) {
	for _, port := range []int32{4140, 4143, 4190, 4191, 3389} {
		if hasInterceptedHTTPPort([]discoveryv1.EndpointPort{{Name: ptr.To("http"), Port: &port}}, "http", 0) {
			t.Fatalf("reserved proxy port %d admitted as a workload backend", port)
		}
	}
	for _, selector := range []map[string]string{nil, {"linkerd.io/control-plane-ns": "untrusted"}, {"app": "valid"}} {
		svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "backend-ns", Name: "target"},
			Spec: corev1.ServiceSpec{Selector: selector, Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolUDP}}}}
		svc.UID = "service"
		if grant := catalog.GatewayReceiver(svc, 80); grant != nil {
			t.Fatalf("invalid selector or non-TCP service enabled: %+v", svc.Spec)
		}
	}
}

func TestSharedRouteReconcilesServiceCreatedAfterRegistry(t *testing.T) {
	ctx := t.Context()
	key := client.ObjectKey{Namespace: "user-space-alice", Name: "wizard"}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name, UID: "fixture-route"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode: srrv1alpha1.RouteModeGateway, EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns: []string{"wizard.example.test"}, Upstream: srrv1alpha1.UpstreamRef{ServiceName: key.Name, Port: 80},
		},
	}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithStatusSubresource(srr).
		WithObjects(srr, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: key.Namespace}}).Build()
	r := &SharedRouteReconciler{Client: c}
	reconcileOnce := func() reconcile.Result {
		t.Helper()
		res, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, key, srr); err != nil {
			t.Fatal(err)
		}
		return res
	}
	if got := reconcileOnce(); got.RequeueAfter <= 0 || srr.Status.Conditions[0].Reason != ReasonBackendMissing {
		t.Fatalf("missing backend only registered once: %+v, %+v", got, srr.Status)
	}
	if err := c.Create(ctx, &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{ClusterIP: "10.96.0.10", Selector: map[string]string{"app": "wizard"},
			Ports: []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt(80), Protocol: corev1.ProtocolTCP}}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := reconcileOnce(); got.RequeueAfter <= 0 || srr.Status.Conditions[0].Reason != ReasonAwaitingDataPlane || srr.Status.HTTPRouteName != "" {
		t.Fatalf("Service creation either stuck or published an unready backend: %+v, %+v", got, srr.Status)
	}
}

// Seed independent Service-owned contracts for the route reconciliation fixtures.
func reconcileRouteFixture(ctx context.Context, c client.Client, gw GatewayRef, r *srrv1alpha1.SharedRouteRegistry) (ReconcileResult, error) {
	var services corev1.ServiceList
	if err := c.List(ctx, &services); err != nil {
		return ReconcileResult{}, err
	}
	seed := func(p *netv1.NetworkPolicy) error {
		if p == nil {
			return nil
		}
		objects := []client.Object{&netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "olares-namespace-default-deny-ingress", Namespace: p.Namespace, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}, p}
		for _, o := range objects {
			if err := c.Create(ctx, o); err != nil && !apierrors.IsAlreadyExists(err) {
				return err
			}
		}
		return nil
	}
	for _, svc := range services.Items {
		for _, port := range svc.Spec.Ports {
			if err := seed(catalog.GatewayReceiver(&svc, port.Port)); err != nil {
				return ReconcileResult{}, err
			}
		}
		if err := seed(catalog.AuthReceiver(&svc, autheliaNSForSRR(r))); err != nil {
			return ReconcileResult{}, err
		}
	}
	return ReconcileSharedRoute(ctx, c, gw, r)
}

func TestRouteWaitsForCurrentReceiverAndRecovers(t *testing.T) {
	ctx := t.Context()
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "demo-shared"}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(8080), Protocol: corev1.ProtocolTCP}}}}
	route := &srrv1alpha1.SharedRouteRegistry{ObjectMeta: metav1.ObjectMeta{Name: "shared-demo-web", Namespace: svc.Namespace, UID: "route"}, Spec: srrv1alpha1.SharedRouteRegistrySpec{HostPatterns: []string{"demo.shared.example"}, Upstream: srrv1alpha1.UpstreamRef{ServiceName: "web", Port: 80}}}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(meshedServiceObjects(svc, route)...).Build()
	check := func(want bool) {
		t.Helper()
		res, err := ReconcileSharedRoute(ctx, c, GatewayRef{}, route)
		if err != nil || (res.Status == metav1.ConditionTrue) != want || (!want && res.Reason != ReasonAwaitingDataPlane) {
			t.Fatalf("ready=%v result=%+v err=%v", want, res, err)
		}
	}
	check(false)
	grant := catalog.GatewayReceiver(svc, 80)
	if err := c.Create(ctx, grant); err != nil {
		t.Fatal(err)
	}
	check(false)
	deny := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: svc.Namespace, Name: "olares-namespace-default-deny-ingress", Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	if err := c.Create(ctx, deny); err != nil {
		t.Fatal(err)
	}
	check(true)
	route.Spec.Upstream.Port = 81
	if result, err := ReconcileSharedRoute(ctx, c, GatewayRef{}, route); err != nil || result.Status != metav1.ConditionFalse || result.Reason != ReasonInvalidSpec {
		t.Fatalf("absent declared port retained a ready route: %+v, %v", result, err)
	}
	route.Spec.Upstream.Port = 80
	check(true)
	spec := grant.Spec.DeepCopy()
	grant.Spec.Ingress[0].From = nil
	if err := c.Update(ctx, grant); err != nil {
		t.Fatal(err)
	}
	check(false)
	grant.Spec = *spec
	if err := c.Update(ctx, grant); err != nil {
		t.Fatal(err)
	}
	check(true)
	for _, changeOwner := range []func(*netv1.NetworkPolicy){
		func(p *netv1.NetworkPolicy) { p.OwnerReferences[0].UID = "previous-service" },
		func(p *netv1.NetworkPolicy) {
			p.OwnerReferences = append(p.OwnerReferences, metav1.OwnerReference{Kind: "ConfigMap", Name: "foreign", UID: "foreign"})
		},
		func(p *netv1.NetworkPolicy) { p.Annotations = map[string]string{"meta.helm.sh/release-name": "other"} },
	} {
		changeOwner(grant)
		if err := c.Update(ctx, grant); err != nil {
			t.Fatal(err)
		}
		check(false)
		grant.OwnerReferences = catalog.GatewayReceiver(svc, 80).OwnerReferences
		grant.Annotations = nil
		if err := c.Update(ctx, grant); err != nil {
			t.Fatal(err)
		}
		check(true)
	}
	route.Spec.RouteMode = srrv1alpha1.RouteModeDirect
	check(true)
	if err := c.Get(ctx, client.ObjectKeyFromObject(grant), grant); err != nil {
		t.Fatal("direct mode removed the shared receiver", err)
	}
}
