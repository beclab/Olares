package routecontrol

import (
	"context"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const sharedNS = "ollamaserver-shared"

func meshGatewayApp() *app.Application {
	return &app.Application{ObjectMeta: metav1.ObjectMeta{Name: "demo", UID: "app-uid", Annotations: map[string]string{gateway.AnnotationRouteMode: "gateway"}}, Spec: app.ApplicationSpec{Name: "demo", Owner: "alice", Namespace: "user-alice", SharedEntrances: []app.Entrance{{Name: "ollama", Host: "sharedentrances-ollama", Port: 8080}}}}
}

func meshGatewaySRR() *srrv1alpha1.SharedRouteRegistry {
	return &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-ollama", Namespace: "user-alice", UID: "uid-mesh-1", OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(meshGatewayApp(), app.SchemeGroupVersion.WithKind("Application"))}},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"ab12cd34.shared.olares.com"},
			Upstream: srrv1alpha1.UpstreamRef{
				ServiceName:      "sharedentrances-ollama",
				ServiceNamespace: sharedNS,
				Port:             8080,
			},
		},
	}
}

func meshGatewaySvc() *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "sharedentrances-ollama", Namespace: sharedNS},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": "ollama"},
			Ports:    []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}},
		},
	}
}

func meshSharedNamespace() *corev1.Namespace {
	return &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   sharedNS,
			Labels: map[string]string{security.NamespaceSharedLabel: "true", constants.ApplicationNameLabel: "demo"},
		},
	}
}

func TestReconcileSharedRoute_GatewayMode_EnablesInjectWithoutControlPlaneGrant(t *testing.T) {
	srr := meshGatewaySRR()
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).
		WithObjects(meshedServiceObjects(meshGatewaySvc(), srr, meshSharedNamespace(), meshGatewayApp())...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	if err := c.Get(t.Context(), types.NamespacedName{
		Namespace: sharedNS, Name: security.SharedLinkerdMeshIngressNPName,
	}, &networkingv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
		t.Fatalf("shared-route writer recreated a broad control-plane grant: %v", err)
	}

	ns := &corev1.Namespace{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: sharedNS}, ns); err != nil {
		t.Fatalf("get ns: %v", err)
	}
	if got := ns.Annotations[mesh.LinkerdInjectAnnotation]; got != mesh.LinkerdInjectEnabled {
		t.Fatalf("linkerd.io/inject = %q, want %q", got, mesh.LinkerdInjectEnabled)
	}
}

func TestReconcileSharedRoute_DirectMode_DisablesInject(t *testing.T) {
	srr := meshGatewaySRR()
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).
		WithObjects(meshedServiceObjects(meshGatewaySvc(), srr, meshSharedNamespace(), meshGatewayApp())...).Build()
	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("seed gateway mode: %v", err)
	}

	srr.Spec.RouteMode = srrv1alpha1.RouteModeDirect
	if err := c.Update(context.Background(), srr); err != nil {
		t.Fatalf("update srr to direct: %v", err)
	}
	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("reconcile direct: %v", err)
	}

	if err := c.Get(context.Background(), types.NamespacedName{
		Namespace: sharedNS, Name: security.SharedLinkerdMeshIngressNPName,
	}, &networkingv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
		t.Fatalf("mesh NP not deleted: err=%v", err)
	}
	ns := &corev1.Namespace{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: sharedNS}, ns); err != nil {
		t.Fatalf("get ns: %v", err)
	}
	if got := ns.Annotations[mesh.LinkerdInjectAnnotation]; got != mesh.LinkerdInjectDisabled {
		t.Fatalf("linkerd.io/inject = %q, want %q", got, mesh.LinkerdInjectDisabled)
	}
}

func TestEnsureSharedNamespaceLinkerdInject_SkipsNonSharedNamespace(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-framework"}}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(ns).Build()

	if err := ensureSharedNamespaceLinkerdInject(context.Background(), c, "os-framework", true); err != nil {
		t.Fatalf("non-shared namespace should be a soft-skip, got %v", err)
	}
	got := &corev1.Namespace{}
	_ = c.Get(context.Background(), types.NamespacedName{Name: "os-framework"}, got)
	if _, ok := got.Annotations[mesh.LinkerdInjectAnnotation]; ok {
		t.Fatalf("controller mutated non-shared namespace: %#v", got.Annotations)
	}
}

func TestEnsureSharedNamespaceLinkerdInject_SkipsMissingNamespace(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).Build()
	if err := ensureSharedNamespaceLinkerdInject(context.Background(), c, "does-not-exist", true); err != nil {
		t.Fatalf("missing namespace should be a soft-skip, got %v", err)
	}
}

func TestEnsureSharedNamespaceLinkerdInject_NoOpWhenAlreadyAtDesired(t *testing.T) {
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:        sharedNS,
			Labels:      map[string]string{security.NamespaceSharedLabel: "true"},
			Annotations: map[string]string{mesh.LinkerdInjectAnnotation: mesh.LinkerdInjectEnabled},
		},
	}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(ns).Build()
	rv := func() string {
		got := &corev1.Namespace{}
		_ = c.Get(context.Background(), types.NamespacedName{Name: sharedNS}, got)
		return got.ResourceVersion
	}()

	if err := ensureSharedNamespaceLinkerdInject(context.Background(), c, sharedNS, true); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	got := &corev1.Namespace{}
	_ = c.Get(context.Background(), types.NamespacedName{Name: sharedNS}, got)
	if got.ResourceVersion != rv {
		t.Fatalf("no-op should not bump ResourceVersion: %q -> %q", rv, got.ResourceVersion)
	}
}

// silence unused client import in case helpers evolve
var _ client.Client

func TestSharedBackendCannotReuseAnotherTenantsEntryReceiver(t *testing.T) {
	ctx := t.Context()
	r := meshGatewaySRR()
	application := meshGatewayApp()
	svc := meshGatewaySvc()
	svc.UID = "backend"
	objects := []client.Object{application, svc, meshSharedNamespace()}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(objects...).Build()
	check := func(want bool) {
		t.Helper()
		err := checkSharedBackendBinding(ctx, c, r, svc, 8080)
		if (err == nil) != want {
			t.Fatalf("allowed=%t err=%v", want, err)
		}
	}
	check(true)
	r.OwnerReferences[0].UID = "replaced"
	check(false)
	r.OwnerReferences[0].UID = application.UID
	r.Namespace = "user-space-bob"
	check(false)
	r.Namespace = application.Spec.Namespace
	private := meshSharedNamespace()
	private.Name = "user-space-bob"
	foreign := svc.DeepCopy()
	foreign.ResourceVersion = ""
	foreign.Namespace = private.Name
	foreign.UID = "foreign"
	for _, o := range []client.Object{private, foreign} {
		if err := c.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkSharedBackendBinding(ctx, c, r, foreign, 8080); err == nil {
		t.Fatal("a private backend became reachable via a shared label")
	}
	duplicate := meshSharedNamespace()
	duplicate.Name = "another-shared"
	other := svc.DeepCopy()
	other.ResourceVersion = ""
	other.Namespace = duplicate.Name
	other.UID = "duplicate"
	for _, o := range []client.Object{duplicate, other} {
		if err := c.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	if err := c.Delete(ctx, other); err != nil {
		t.Fatal(err)
	}
	check(true)
}

func TestSharedBackendGrantRevokedOnRebindingAndRouteDeletion(t *testing.T) {
	ctx := t.Context()
	route := meshGatewaySRR()
	appObj := meshGatewayApp()
	ns := meshSharedNamespace()
	svc := meshGatewaySvc()
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(meshedServiceObjects(svc, route, ns, appObj)...).Build()
	check := func(srr *srrv1alpha1.SharedRouteRegistry, namespace string, present bool) {
		t.Helper()
		p := backendReferenceGrant(srr, namespace, svc.Name)
		err := c.Get(ctx, client.ObjectKeyFromObject(p), p)
		if (present && err != nil) || (!present && !apierrors.IsNotFound(err)) {
			t.Fatalf("expected grant for %s in %s present=%v: %v", srr.Name, namespace, present, err)
		}
	}
	other := route.DeepCopy()
	other.Name = "other-entrance"
	for _, r := range []*srrv1alpha1.SharedRouteRegistry{route, other} {
		if err := applyReferenceGrant(ctx, c, r, ns.Name, svc.Name); err != nil {
			t.Fatal(err)
		}
		check(r, ns.Name, true)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(ns), ns); err != nil {
		t.Fatal(err)
	}
	ns.Labels[constants.ApplicationNameLabel] = "unrelated"
	if err := c.Update(ctx, ns); err != nil {
		t.Fatal(err)
	}
	res, err := reconcileSharedRoute(ctx, c, GatewayRef{}, route, inspectRouteTraffic)
	if err != nil || res.Status != metav1.ConditionFalse {
		t.Fatal(res, err)
	}
	check(route, ns.Name, false)
	check(other, ns.Name, true)
	if err := applyReferenceGrant(ctx, c, other, "another-shared", "other-web"); err != nil {
		t.Fatal(err)
	}
	check(other, ns.Name, false)
	check(other, "another-shared", true)
	reconciler := SharedRouteReconciler{observe: inspectRouteTraffic, Client: c}
	if _, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(other)}); err != nil {
		t.Fatal(err)
	}
	check(other, "another-shared", false)
}
