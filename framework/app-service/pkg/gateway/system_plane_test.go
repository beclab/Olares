package gateway

import (
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"reflect"
	"testing"

	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/stretchr/testify/require"
)

func TestSystemPlaneHostPatternsOwner(t *testing.T) {
	auth := SystemPlaneServices[0]
	got := SystemPlaneHostPatterns(auth, "alice.olares.com", "alice", false)
	want := []string{"auth.alice.olares.com", "auth.alice.olares.local"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("auth hosts=%v want %v", got, want)
	}

	profile := SystemPlaneServices[3]
	got = SystemPlaneHostPatterns(profile, "alice.olares.com", "alice", false)
	want = []string{"alice.olares.com", "alice.olares.local"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("profile hosts=%v want %v", got, want)
	}
}

func TestReadyWizardHostsRequiresCurrentTenantRoute(t *testing.T) {
	ctx := t.Context()
	scheme := runtime.NewScheme()
	require.NoError(t, srrv1alpha1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&srrv1alpha1.SharedRouteRegistry{}).Build()
	const zone = "owner.olares.com"
	for _, user := range []string{"alice", "bob"} {
		require.NoError(t, EnsureSystemPlaneRoutes(ctx, c, user, zone, "user-space-"+user, true))
	}
	setReady := func(user, reason string, current bool) {
		t.Helper()
		var r srrv1alpha1.SharedRouteRegistry
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "user-space-" + user, Name: "sys-wizard"}, &r))
		generation := r.Generation
		if !current {
			generation++
		}
		r.Status.HTTPRouteName = r.Name
		r.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: reason, ObservedGeneration: generation}}
		require.NoError(t, c.Status().Update(ctx, &r))
	}
	check := func(user, ownerZone string, want []string) {
		t.Helper()
		hosts, err := ReadyWizardHosts(ctx, c, user, ownerZone)
		if err != nil || !reflect.DeepEqual(hosts, want) {
			t.Fatalf("activation hosts for %s/%s = %v, %v; want %v", user, ownerZone, hosts, err, want)
		}
	}
	check("alice", zone, nil)
	setReady("alice", WizardEntryReadyReason, true)
	check("alice", zone, []string{"wizard-alice.owner.olares.com", "wizard-alice.owner.olares.local"})
	check("alice", "different.olares.com", nil)
	setReady("bob", "Reconciled", true)
	check("bob", zone, nil)
	setReady("bob", WizardEntryReadyReason, false)
	check("bob", zone, nil)
	setReady("bob", WizardEntryReadyReason, true)
	check("bob", zone, []string{"wizard-bob.owner.olares.com", "wizard-bob.owner.olares.local"})
}

func TestSystemPlaneHostPatternsEphemeralWizardOnly(t *testing.T) {
	wizard := SystemPlaneServices[2]
	got := SystemPlaneHostPatterns(wizard, "alice.olares.com", "guest1", true)
	want := []string{"wizard-guest1.alice.olares.com", "wizard-guest1.alice.olares.local"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ephemeral wizard hosts=%v want %v", got, want)
	}
	if h := SystemPlaneHostPatterns(SystemPlaneServices[0], "alice.olares.com", "guest1", true); len(h) != 0 {
		t.Fatalf("ephemeral auth should be empty, got %v", h)
	}
	if h := SystemPlaneHostPatterns(SystemPlaneServices[3], "alice.olares.com", "guest1", true); len(h) != 0 {
		t.Fatalf("ephemeral profile should be empty, got %v", h)
	}
}

func TestDirectSystemEntrancesFollowRegisteredTenantAndApplication(t *testing.T) {
	ctx := t.Context()
	zone := "alice.example.org"
	ns := "user-space-alice"
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "zone-ssl-config", Namespace: ns}, Data: map[string]string{"zone": zone}}
	a := &app.Application{ObjectMeta: metav1.ObjectMeta{Name: ns + "-olares-app", UID: "system-app", Annotations: map[string]string{AnnotationRouteMode: AnnotationRouteModeGateway}},
		Spec: app.ApplicationSpec{Name: "olares-app", Appid: "olares-app", Namespace: ns, Owner: "alice"}}
	for _, name := range []string{"files", "share", "vault", "market", "settings", "profile", "dashboard", "control-hub", "headscale"} {
		a.Spec.Entrances = append(a.Spec.Entrances, app.Entrance{Name: name, Host: name + "-service", Port: 80})
	}
	c := fake.NewClientBuilder().WithScheme(producerTestScheme(t)).WithObjects(a, cm).Build()
	require.NoError(t, EnsureSystemPlaneRoutes(ctx, c, "alice", zone, ns, false))
	for _, name := range []string{"sys-desktop", "sys-profile", "sys-auth", "sys-wizard"} {
		var r srrv1alpha1.SharedRouteRegistry
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &r))
		if name == "sys-wizard" || name == "sys-auth" {
			require.Error(t, CheckSystemAuthEntrance(ctx, c, &r))
			continue
		}
		require.NoError(t, CheckSystemAuthEntrance(ctx, c, &r))
		r.Spec.HostPatterns = append(r.Spec.HostPatterns, "desktop.bob.example.org")
		require.Error(t, CheckSystemAuthEntrance(ctx, c, &r))
	}
	for i, e := range a.Spec.Entrances {
		svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: e.Host}}
		spec, err := BuildSpecForEntrance(a, e, i, len(a.Spec.Entrances), svc, "example.org", srrv1alpha1.EntranceClassApplication)
		require.NoError(t, err)
		spec.HostPatterns, err = bindApplicationAuthorities(a.EffectiveSettings("alice"), e.Name, zone, spec.HostPatterns)
		require.NoError(t, err)
		_, err = ReconcileForEntrance(ctx, c, a, e, spec)
		require.NoError(t, err)
		var r srrv1alpha1.SharedRouteRegistry
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: ns, Name: ResourceNameForEntranceApp(a.Spec.Appid, e.Name)}, &r))
		require.NoError(t, CheckSystemAuthEntrance(ctx, c, &r))
		for _, edit := range []func(*srrv1alpha1.SharedRouteRegistry){
			func(x *srrv1alpha1.SharedRouteRegistry) { x.OwnerReferences[0].UID = "replaced" },
			func(x *srrv1alpha1.SharedRouteRegistry) { x.Spec.Upstream.ServiceName = "unregistered" },
			func(x *srrv1alpha1.SharedRouteRegistry) { x.Annotations[AnnotationExtAuthUser] = "bob" },
			func(x *srrv1alpha1.SharedRouteRegistry) { x.Spec.HostPatterns = []string{"files.bob.example.org"} },
		} {
			invalid := r.DeepCopy()
			edit(invalid)
			require.Error(t, CheckSystemAuthEntrance(ctx, c, invalid))
		}
	}
}
