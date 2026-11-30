package gateway

import (
	"context"
	"errors"
	"slices"
	"testing"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/beclab/Olares/framework/app-service/pkg/cluster"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

func producerTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(s); err != nil {
		t.Fatalf("add application scheme: %v", err)
	}
	if err := iamv1alpha2.AddToScheme(s); err != nil {
		t.Fatalf("add user scheme: %v", err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatalf("add core scheme: %v", err)
	}
	if err := srrv1alpha1.AddToScheme(s); err != nil {
		t.Fatalf("add srr scheme: %v", err)
	}
	return s
}

func TestSharedRouteProducerReconcilerSetsEntranceClassShared(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()

	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "demo",
			Namespace: "default",
			Annotations: map[string]string{
				AnnotationRouteMode: AnnotationRouteModeGateway,
			},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Name:      "demo",
			Namespace: "demo-shared",
			Appid:     "demo1234",
			SharedEntrances: []appv1alpha1.Entrance{
				{Name: "web", Host: "demo-svc", Port: 8080},
			},
		},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}

	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(app, svc).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	if err := r.reconcileApp(context.Background(), app); err != nil {
		t.Fatalf("reconcileApp: %v", err)
	}

	name := ResourceNameForEntrance(app.Spec.Appid, app.Spec.SharedEntrances[0].Name)
	got := &srrv1alpha1.SharedRouteRegistry{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: app.Spec.Namespace, Name: name}, got); err != nil {
		t.Fatalf("get SRR: %v", err)
	}
	if got.Spec.EntranceClass != srrv1alpha1.EntranceClassShared {
		t.Fatalf("srr.spec.entranceClass = %q, want %q", got.Spec.EntranceClass, srrv1alpha1.EntranceClassShared)
	}
}

func TestSharedRouteProducerReconcilerBuildsApplicationSRRs(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()

	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "demo",
			Namespace: "default",
			Annotations: map[string]string{
				AnnotationRouteMode: AnnotationRouteModeGateway,
			},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Owner:     "alice",
			Name:      "demo",
			Namespace: "demo-user",
			Appid:     "demo1234",
			Entrances: []appv1alpha1.Entrance{
				{Name: "web", Host: "web-svc", Port: 8080},
				{Name: "api", Host: "api-svc", Port: 9090},
			},
		},
	}
	webSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web-svc", Namespace: "demo-user"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	apiSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "api-svc", Namespace: "demo-user"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 9090, Protocol: corev1.ProtocolTCP}}},
	}

	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(app, registeredTestZone(), webSvc, apiSvc).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	if err := r.reconcileApp(context.Background(), app); err != nil {
		t.Fatalf("reconcileApp: %v", err)
	}

	for i, entrance := range app.Spec.Entrances {
		name := ResourceNameForEntranceApp(app.Spec.Appid, entrance.Name)
		got := &srrv1alpha1.SharedRouteRegistry{}
		if err := c.Get(context.Background(), types.NamespacedName{Namespace: app.Spec.Namespace, Name: name}, got); err != nil {
			t.Fatalf("get application SRR %q: %v", name, err)
		}
		if got.Spec.EntranceClass != srrv1alpha1.EntranceClassApplication {
			t.Fatalf("%s entranceClass = %q, want %q", name, got.Spec.EntranceClass, srrv1alpha1.EntranceClassApplication)
		}
		wantHost := appv1alpha1.EntranceID(app.Spec.Appid, i, len(app.Spec.Entrances)) + ".frontdoor.example.net"
		if len(got.Spec.HostPatterns) != 2 || got.Spec.HostPatterns[0] != wantHost {
			t.Fatalf("%s hostPatterns = %v, want %q", name, got.Spec.HostPatterns, wantHost)
		}
	}
}

func TestSharedRouteProducerReconcilerApplicationUsesThirdLevelOverride(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()

	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "default",
			Annotations: map[string]string{
				AnnotationRouteMode: AnnotationRouteModeGateway,
			},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Owner:     "alice",
			Name:      "router",
			Namespace: "router-shared",
			Appid:     "f3395cd5",
			Settings: map[string]string{
				"defaultThirdLevelDomainConfig": `[{"appName":"router","entranceName":"web","thirdLevelDomain":"router"}]`,
			},
			Entrances: []appv1alpha1.Entrance{
				{Name: "web", Host: "web-svc", Port: 8080},
				{Name: "api", Host: "api-svc", Port: 9090},
			},
		},
	}
	webSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web-svc", Namespace: "router-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	apiSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "api-svc", Namespace: "router-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 9090, Protocol: corev1.ProtocolTCP}}},
	}

	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(app, registeredTestZone(), webSvc, apiSvc).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	if err := r.reconcileApp(context.Background(), app); err != nil {
		t.Fatalf("reconcileApp: %v", err)
	}

	webName := ResourceNameForEntranceApp(app.Spec.Appid, "web")
	got := &srrv1alpha1.SharedRouteRegistry{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: app.Spec.Namespace, Name: webName}, got); err != nil {
		t.Fatalf("get web SRR: %v", err)
	}
	if len(got.Spec.HostPatterns) != 4 ||
		got.Spec.HostPatterns[0] != "router.frontdoor.example.net" ||
		got.Spec.HostPatterns[2] != appv1alpha1.EntranceID(app.Spec.Appid, 0, len(app.Spec.Entrances))+".frontdoor.example.net" {
		t.Fatalf("web hostPatterns = %v, want exact registered zone and local aliases for router and hash", got.Spec.HostPatterns)
	}
}

func TestSharedRouteProducerReconcilerSingleApplicationEntranceUsesBareAppID(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()

	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "demo",
			Namespace: "default",
			Annotations: map[string]string{
				AnnotationRouteMode: AnnotationRouteModeGateway,
			},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Owner:     "alice",
			Name:      "demo",
			Namespace: "demo-user",
			Appid:     "demo1234",
			Settings:  map[string]string{"customDomain": `{"web":{"third_party_domain":"console.partner.example"}}`},
			Entrances: []appv1alpha1.Entrance{
				{Name: "web", Host: "web-svc", Port: 8080},
			},
		},
	}
	webSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web-svc", Namespace: "demo-user"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}

	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(app, registeredTestZone(), webSvc).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	if err := r.reconcileApp(context.Background(), app); err != nil {
		t.Fatalf("reconcileApp: %v", err)
	}

	name := ResourceNameForEntranceApp(app.Spec.Appid, app.Spec.Entrances[0].Name)
	got := &srrv1alpha1.SharedRouteRegistry{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: app.Spec.Namespace, Name: name}, got); err != nil {
		t.Fatalf("get application SRR: %v", err)
	}
	wantHost := app.Spec.Appid + ".frontdoor.example.net"
	if len(got.Spec.HostPatterns) != 3 || got.Spec.HostPatterns[0] != wantHost ||
		got.Spec.HostPatterns[2] != "console.partner.example" || got.Annotations[AnnotationExtAuthUser] != "alice" {
		t.Fatalf("single entrance hostPatterns = %v, want %q", got.Spec.HostPatterns, wantHost)
	}
	if err := c.Delete(context.Background(), registeredTestZone()); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileApp(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: app.Spec.Namespace, Name: name}, got); !apierrors.IsNotFound(err) {
		t.Fatalf("deleted zone left an active entrance: %v", err)
	}

}

func TestSharedRouteProducerReconcilerNotOptedInDeletesOwnedSRRs(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()

	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "demo",
			Namespace: "default",
		},
		Spec: appv1alpha1.ApplicationSpec{
			Name:      "demo",
			Namespace: "demo-user",
			Appid:     "demo1234",
			Entrances: []appv1alpha1.Entrance{
				{Name: "web", Host: "web-svc", Port: 8080},
			},
		},
	}
	targetAppSRR := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-demo1234-web",
			Namespace: "demo-user",
			Labels: map[string]string{
				"app.kubernetes.io/instance": "demo",
			},
		},
	}
	targetSharedSRR := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-demo1234-web",
			Namespace: "demo-user",
			Labels: map[string]string{
				"app.kubernetes.io/instance": "demo",
			},
		},
	}
	otherAppSRR := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-demo9999-web",
			Namespace: "demo-user",
			Labels: map[string]string{
				"app.kubernetes.io/instance": "other",
			},
		},
	}

	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).
		WithObjects(app, targetAppSRR, targetSharedSRR, otherAppSRR).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	if err := r.reconcileApp(context.Background(), app); err != nil {
		t.Fatalf("reconcileApp: %v", err)
	}

	for _, name := range []string{"app-demo1234-web", "shared-demo1234-web"} {
		err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-user", Name: name}, &srrv1alpha1.SharedRouteRegistry{})
		if !apierrors.IsNotFound(err) {
			t.Fatalf("expected %s to be deleted, get err=%v", name, err)
		}
	}

	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-user", Name: "app-demo9999-web"},
		&srrv1alpha1.SharedRouteRegistry{}); err != nil {
		t.Fatalf("unrelated SRR must be kept: %v", err)
	}
}

func TestSharedRouteProducerReconcilerPrunesSharedAndApplicationSeparately(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()

	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "demo",
			Namespace: "default",
			Annotations: map[string]string{
				AnnotationRouteMode: AnnotationRouteModeGateway,
			},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Owner:     "alice",
			Name:      "demo",
			Namespace: "demo-user",
			Appid:     "demo1234",
			SharedEntrances: []appv1alpha1.Entrance{
				{Name: "shared-web", Host: "shared-svc", Port: 8080},
			},
			Entrances: []appv1alpha1.Entrance{
				{Name: "app-web", Host: "app-svc", Port: 8081},
			},
		},
	}
	sharedSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-svc", Namespace: "demo-user"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	appSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "app-svc", Namespace: "demo-user"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8081, Protocol: corev1.ProtocolTCP}}},
	}
	staleShared := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-demo1234-old",
			Namespace: "demo-user",
			Labels: map[string]string{
				"app.kubernetes.io/instance": "demo",
			},
		},
	}
	staleApp := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-demo1234-old",
			Namespace: "demo-user",
			Labels: map[string]string{
				"app.kubernetes.io/instance": "demo",
			},
		},
	}

	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).
		WithObjects(app, registeredTestZone(), sharedSvc, appSvc, staleShared, staleApp).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	if err := r.reconcileApp(context.Background(), app); err != nil {
		t.Fatalf("reconcileApp: %v", err)
	}

	sharedName := ResourceNameForEntrance(app.Spec.Appid, app.Spec.SharedEntrances[0].Name)
	appName := ResourceNameForEntranceApp(app.Spec.Appid, app.Spec.Entrances[0].Name)
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-user", Name: sharedName},
		&srrv1alpha1.SharedRouteRegistry{}); err != nil {
		t.Fatalf("shared SRR should exist: %v", err)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-user", Name: appName},
		&srrv1alpha1.SharedRouteRegistry{}); err != nil {
		t.Fatalf("application SRR should exist: %v", err)
	}

	for _, name := range []string{"shared-demo1234-old", "app-demo1234-old"} {
		err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-user", Name: name},
			&srrv1alpha1.SharedRouteRegistry{})
		if !apierrors.IsNotFound(err) {
			t.Fatalf("expected stale SRR %s to be pruned, get err=%v", name, err)
		}
	}
}

func registeredTestZone() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "user-space-alice", Name: "zone-ssl-config"},
		Data:       map[string]string{"zone": "frontdoor.example.net"},
	}
}

func TestSharedAppPublishesBrowserEntranceForActivatedViewer(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()
	const ns = "llamacppllmbasev3a0246c-shared"
	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name: "llamacppllmbasev3a0246c", Namespace: ns, UID: "llamacpp-uid",
			Labels:      map[string]string{appv1alpha1.AppSharedLabel: appv1alpha1.AppSharedTrue},
			Annotations: map[string]string{AnnotationRouteMode: AnnotationRouteModeGateway},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Owner: "alice", Name: "llamacppllmbasev3a0246c", Namespace: ns, Appid: "7345fb8d",
			Entrances: []appv1alpha1.Entrance{{Name: "llamacppclient", Host: "download-svc", Port: 8090}},
			UserSettings: map[string]map[string]string{
				"vodevtet": {"customDomain": `{"llamacppclient":{"third_party_domain":"other.example.net"}}`},
			},
		},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "download-svc", Namespace: ns},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8090, Protocol: corev1.ProtocolTCP}}},
	}
	viewer := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "vodevtet", Annotations: map[string]string{
		"bytetrade.io/owner-role": "normal", "bytetrade.io/wizard-status": "completed",
	}}}
	viewer.Status.State = "Created"
	zone := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "zone-ssl-config", Namespace: "user-space-vodevtet"},
		Data:       map[string]string{"zone": "vodevtet.olares.com"},
	}
	ctx := context.Background()
	zoneReadErr := errors.New("temporary viewer zone read failure")
	failZoneRead := false
	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(app, svc, viewer, zone, registeredTestZone()).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if failZoneRead && key == client.ObjectKeyFromObject(zone) {
					return zoneReadErr
				}
				return c.Get(ctx, key, obj, opts...)
			},
		}).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	req := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(app)}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	var routes srrv1alpha1.SharedRouteRegistryList
	if err := c.List(ctx, &routes, client.InNamespace(ns)); err != nil {
		t.Fatal(err)
	}
	if len(routes.Items) != 2 {
		t.Fatalf("expected owner and viewer routes, got %d", len(routes.Items))
	}
	viewerIndex := slices.IndexFunc(routes.Items, func(route srrv1alpha1.SharedRouteRegistry) bool {
		return route.Annotations[AnnotationBrowserViewer] == viewer.Name
	})
	if viewerIndex < 0 {
		t.Fatal("activated user's route is missing")
	}
	viewerRoute := routes.Items[viewerIndex]
	if !slices.Equal(viewerRoute.Spec.HostPatterns, []string{"7345fb8d.vodevtet.olares.com", "7345fb8d.vodevtet.olares.local"}) ||
		viewerRoute.Annotations[AnnotationExtAuthUser] != viewer.Name || viewerRoute.Annotations[AnnotationAuthMode] != AuthModeExtAuth ||
		viewerRoute.Spec.EntranceClass != srrv1alpha1.EntranceClassApplication || viewerRoute.Spec.Upstream.ServiceNamespace != ns ||
		viewerRoute.Spec.Upstream.ServiceName != svc.Name || viewerRoute.Spec.Upstream.Port != 8090 || !metav1.IsControlledBy(&viewerRoute, app) {
		t.Fatalf("unexpected viewer binding: %+v", viewerRoute)
	}
	viewerKey := client.ObjectKeyFromObject(&viewerRoute)
	failZoneRead = true
	if _, err := r.Reconcile(ctx, req); !errors.Is(err, zoneReadErr) {
		t.Fatalf("expected a retry for the viewer zone read: %v", err)
	}
	if err := c.Get(ctx, viewerKey, &viewerRoute); err != nil {
		t.Fatalf("temporary zone read failure withdrew the existing route: %v", err)
	}
	failZoneRead = false
	viewer.Annotations["bytetrade.io/wizard-status"] = "pending"
	if err := c.Update(ctx, viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := c.List(ctx, &routes, client.InNamespace(ns)); err != nil {
		t.Fatal(err)
	}
	if len(routes.Items) != 1 || routes.Items[0].Annotations[AnnotationBrowserViewer] != "" ||
		!slices.Contains(routes.Items[0].Spec.HostPatterns, "7345fb8d.frontdoor.example.net") {
		t.Fatalf("expected only the owner's route after viewer deactivation, got %+v", routes.Items)
	}
	viewer.Annotations["bytetrade.io/wizard-status"] = "completed"
	if err := c.Update(ctx, viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, viewerKey, &viewerRoute); err != nil {
		t.Fatalf("expected the reactivated viewer's route: %v", err)
	}
	delete(app.Labels, appv1alpha1.AppSharedLabel)
	if err := c.Update(ctx, app); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, svc); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err == nil {
		t.Fatal("expected missing backing Service to prevent the owner's route update")
	}
	if err := c.Get(ctx, viewerKey, &viewerRoute); !apierrors.IsNotFound(err) {
		t.Fatalf("expected viewer route to be revoked after unsharing: %v", err)
	}
}

func TestSharedRouterViewerFollowsActivationAndZoneForAnyRole(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()
	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name: "router", Namespace: "router-shared", UID: "router-uid",
			Labels:      map[string]string{appv1alpha1.AppSharedLabel: appv1alpha1.AppSharedTrue},
			Annotations: map[string]string{AnnotationRouteMode: AnnotationRouteModeGateway},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Owner: "alice", Name: "router", Namespace: "router-shared", Appid: "f3395cd5",
			Settings: map[string]string{
				"defaultThirdLevelDomainConfig": `[{"appName":"router","entranceName":"router-frontend","thirdLevelDomain":"router"}]`,
			},
			Entrances: []appv1alpha1.Entrance{{Name: "router-frontend", Host: "router-svc", Port: 80}},
		},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "router-svc", Namespace: "router-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP}}},
	}
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "bob", Annotations: map[string]string{
		"bytetrade.io/owner-role": "normal", "bytetrade.io/wizard-status": "pending",
	}}}
	user.Status.State = "Created"
	zone := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "zone-ssl-config", Namespace: "user-space-bob"},
		Data: map[string]string{"zone": "bobs-zone.olares.com"}}
	scheme := producerTestScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, registeredTestZone(), svc, user).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	ctx := context.Background()
	reconcileRequest := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(app)}
	reconcile := func(wantViewer bool) {
		t.Helper()
		if _, err := r.Reconcile(ctx, reconcileRequest); err != nil {
			t.Fatal(err)
		}
		var list srrv1alpha1.SharedRouteRegistryList
		if err := c.List(ctx, &list, client.InNamespace("router-shared")); err != nil {
			t.Fatal(err)
		}
		wantCount := 1
		if wantViewer {
			wantCount = 2
		}
		if len(list.Items) != wantCount {
			t.Fatalf("found %d routes, want %d", len(list.Items), wantCount)
		}
		if !wantViewer {
			return
		}
		for _, route := range list.Items {
			if route.Annotations[AnnotationBrowserViewer] != "bob" {
				continue
			}
			if route.Annotations[AnnotationExtAuthUser] != "bob" || route.Annotations[AnnotationAuthMode] != AuthModeExtAuth ||
				!metav1.IsControlledBy(&route, app) || route.Spec.Upstream.ServiceName != svc.Name ||
				!slices.Equal(route.Spec.HostPatterns, []string{
					"router.bobs-zone.olares.com", "router.bobs-zone.olares.local",
					"f3395cd5.bobs-zone.olares.com", "f3395cd5.bobs-zone.olares.local",
				}) {
				t.Fatalf("unexpected viewer binding: %v", route)
			}
			return
		}
		t.Fatal("activated user viewer route missing")
	}
	reconcile(false)
	user.Annotations["bytetrade.io/wizard-status"] = "completed"
	if err := c.Update(ctx, user); err != nil {
		t.Fatal(err)
	}
	reconcile(false)
	if err := c.Create(ctx, zone); err != nil {
		t.Fatal(err)
	}
	reconcile(true)
	zone.Data["zone"] = "*.invalid.example"
	if err := c.Update(ctx, zone); err != nil {
		t.Fatal(err)
	}
	reconcile(false)
	zone.Data["zone"] = "bobs-zone.olares.com"
	if err := c.Update(ctx, zone); err != nil {
		t.Fatal(err)
	}
	reconcile(true)
	user.Annotations["bytetrade.io/owner-role"] = "admin"
	if err := c.Update(ctx, user); err != nil {
		t.Fatal(err)
	}
	reconcile(true)
	user.Annotations["bytetrade.io/owner-role"] = "normal"
	if err := c.Update(ctx, user); err != nil {
		t.Fatal(err)
	}
	reconcile(true)
	zone.Data["zone"] = registeredTestZone().Data["zone"]
	if err := c.Update(ctx, zone); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, reconcileRequest); err == nil {
		t.Fatal("accepted a viewer authority already owned by the installer's route")
	}
	if _, err := r.reconcileSharedViewer(ctx, app, user.Name, "invalid/domain"); err == nil {
		t.Fatal("accepted an invalid platform domain")
	}
	zone.Data["zone"] = "bobs-zone.olares.com"
	if err := c.Update(ctx, zone); err != nil {
		t.Fatal(err)
	}
	reconcile(true)
	svc.Spec.Ports = []corev1.ServicePort{{Port: 81, Protocol: corev1.ProtocolTCP}}
	if err := c.Update(ctx, svc); err != nil {
		t.Fatal(err)
	}
	if name, err := r.reconcileSharedViewer(ctx, app, user.Name, "olares.com"); len(name) != 0 || err == nil {
		t.Fatalf("viewer accepted Router without its declared TCP port: %q, %v", name, err)
	}
	user.Annotations["bytetrade.io/wizard-status"] = "pending"
	if err := c.Update(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, svc); err != nil {
		t.Fatal(err)
	}
	if name, err := r.reconcileSharedViewer(ctx, app, user.Name, "olares.com"); len(name) == 0 || err == nil {
		t.Fatalf("viewer did not retry the unavailable Router Service: %q, %v", name, err)
	}
	if _, err := r.Reconcile(ctx, reconcileRequest); err == nil {
		t.Fatal("expected missing Router Service to prevent the owner's route update")
	}
	var list srrv1alpha1.SharedRouteRegistryList
	if err := c.List(ctx, &list, client.InNamespace(app.Spec.Namespace)); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Annotations[AnnotationBrowserViewer] != "" {
		t.Fatal("a broken owner route prevented revocation of the deactivated viewer")
	}
}

func TestProducerEventLookupAndReconcileErrors(t *testing.T) {
	ctx := context.Background()
	app := &appv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Namespace: "router-shared", Name: "router", Labels: map[string]string{"app": "router"}}}
	scheme := producerTestScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	req := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(app)}
	matches := r.requestsForApplications(ctx, client.MatchingLabels{"app": "router"})
	if !slices.Equal(matches, []reconcile.Request{req}) ||
		len(r.requestsForApplications(ctx, client.MatchingLabels{"app": "other"})) != 0 {
		t.Fatalf("unexpected application event requests: %v", matches)
	}
	if err := c.Delete(ctx, app); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatalf("deleted application should reconcile without error: %v", err)
	}
	unavailable := errors.New("API unavailable")
	r.Client = fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return unavailable
		},
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return unavailable
		},
	}).Build()
	if len(r.requestsForApplications(ctx, client.MatchingLabels{"app": "router"})) != 0 {
		t.Fatal("failed application list produced requests")
	}
	if _, err := r.Reconcile(ctx, req); !errors.Is(err, unavailable) {
		t.Fatalf("reconcile must retry a failed read: %v", err)
	}
	if _, err := registeredApplicationZone(ctx, r.Client, "bob"); !errors.Is(err, unavailable) {
		t.Fatalf("zone lookup must preserve the read error: %v", err)
	}
	serviceApp := &appv1alpha1.Application{
		Spec: appv1alpha1.ApplicationSpec{Namespace: "router-shared"},
	}
	if _, err := resolveApplicationEntranceService(ctx, r.Client, serviceApp, "router-svc"); !errors.Is(err, unavailable) {
		t.Fatalf("service lookup must preserve the read error: %v", err)
	}
	if _, err := resolveApplicationEntranceService(ctx, r.Client, serviceApp, ""); err == nil || errors.Is(err, unavailable) {
		t.Fatalf("an empty service name must be rejected before the lookup: %v", err)
	}
}

func TestSharedViewerReconcileRetriesFailedEligibilityLookups(t *testing.T) {
	ctx := context.Background()
	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name: "demo", Namespace: "demo-shared",
			Labels:      map[string]string{appv1alpha1.AppSharedLabel: appv1alpha1.AppSharedTrue},
			Annotations: map[string]string{AnnotationRouteMode: AnnotationRouteModeGateway},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Name: "demo", Namespace: "demo-shared", Appid: "demo1234", Owner: "alice",
			Entrances: []appv1alpha1.Entrance{{Name: "web", Host: "web", Port: 80}},
		},
	}
	for _, failUsers := range []bool{true, false} {
		unavailable := errors.New("API unavailable")
		c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(app).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, isUsers := list.(*iamv1alpha2.UserList); isUsers == failUsers {
						return unavailable
					}
					return c.List(ctx, list, opts...)
				},
			}).Build()
		r := &SharedRouteProducerReconciler{Client: c}
		if err := r.reconcileApp(ctx, app); !errors.Is(err, unavailable) {
			t.Fatalf("viewer reconciliation must retry failed list (user list=%t): %v", failUsers, err)
		}
	}
}

func TestApplicationAuthoritiesRejectMalformedOverrides(t *testing.T) {
	for _, raw := range []string{`{`, `{"web":{"third_level_domain":"*"}}`, `{"web":{"third_party_domain":"*.example.org"}}`} {
		if _, err := bindApplicationAuthorities(map[string]string{"customDomain": raw}, "web",
			"alice.olares.com", []string{"router.*.olares.com"}); err == nil {
			t.Fatalf("accepted invalid custom domain configuration %q", raw)
		}
	}
}

func TestRouterDoesNotPublishAnUnrelatedEntrance(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(registeredTestZone()).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	app := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{
		Appid: "f3395cd5", Namespace: "router-shared", Name: "router",
		Entrances: []appv1alpha1.Entrance{{Name: "router-frontend", Host: "other-svc", Port: 80}},
	}}
	if name, err := r.reconcileSharedViewer(ctx, app, "alice", "olares.com"); len(name) != 0 || err != nil {
		t.Fatalf("published a non-Router upstream: %q, %v", name, err)
	}
}

func TestProducerIgnoresIncompleteApplicationEntrances(t *testing.T) {
	cluster.PrimePlatformDomainForTest("olares.com")
	defer cluster.ResetPlatformDomainForTest()
	ctx := context.Background()
	app := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: "demo-alice",
			Annotations: map[string]string{AnnotationRouteMode: AnnotationRouteModeGateway}},
		Spec: appv1alpha1.ApplicationSpec{
			Name: "demo", Namespace: "demo-alice", Appid: "abc123", Owner: "alice",
			Entrances: []appv1alpha1.Entrance{{Host: "web"}, {Name: "web"}},
		},
	}
	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(app, registeredTestZone()).Build()
	r := &SharedRouteProducerReconciler{Client: c}
	if _, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(app)}); err != nil {
		t.Fatal(err)
	}
	var routes srrv1alpha1.SharedRouteRegistryList
	if err := c.List(ctx, &routes); err != nil || len(routes.Items) != 0 {
		t.Fatalf("incomplete entrances published routes: %v, %v", routes.Items, err)
	}
}
