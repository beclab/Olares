package routecontrol

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func windowsRouteFixture() (*core.Namespace, *app.Application, *app.ApplicationManager, *srr.SharedRouteRegistry, EntryBinding) {
	ns := &core.Namespace{}
	ns.Name, ns.UID, ns.Status.Phase = "windows-alice", "namespace", core.NamespaceActive
	ns.Labels = map[string]string{NamespaceOwnerLabel: "alice", constants.ApplicationInstallUserLabel: "alice"}
	a := &app.Application{}
	a.Name, a.UID = app.AppResourceName("windows", ns.Name), "application"
	a.Spec.Name, a.Spec.Namespace, a.Spec.Owner, a.Spec.Appid = "windows", ns.Name, "alice", "0f4137ed"
	a.Spec.Entrances = []app.Entrance{{Name: "vnc-svc", Host: "windows-svc", Port: 8006, AuthLevel: "private"}}
	m := &app.ApplicationManager{}
	m.Name, m.UID = a.Name, "manager"
	m.Spec.Type, m.Spec.AppOwner, m.Spec.AppName, m.Spec.AppNamespace = app.App, "alice", "windows", ns.Name
	r := &srr.SharedRouteRegistry{}
	r.Name, r.Namespace, r.UID, r.Generation = "app-0f4137ed-vnc-svc", ns.Name, "registry", 1
	r.OwnerReferences = []meta.OwnerReference{*meta.NewControllerRef(a, app.SchemeGroupVersion.WithKind("Application"))}
	r.Annotations = map[string]string{"gateway.olares.io/extauth-user": "alice"}
	r.Spec.EntranceClass, r.Spec.RouteMode = srr.EntranceClassApplication, srr.RouteModeGateway
	r.Spec.Upstream = srr.UpstreamRef{ServiceName: "windows-svc", ServiceNamespace: ns.Name, Port: 8006}
	r.Spec.HostPatterns = []string{"0f4137ed.alice.example", "0f4137ed.alice.olares.local"}
	b := EntryBinding{Owner: "alice", OwnerUID: "owner", Zone: "alice.example"}
	return ns, a, m, r, b
}

func TestApplicationRouteDefaultAuthLevel(t *testing.T) {
	ns, a, m, r, b := windowsRouteFixture()
	// The manager retains the manifest. The application controller fills in private.
	for _, tc := range []struct {
		name, field string
		allow       bool
	}{
		{"unknown", `,"authLevel":"guest"`, false},
		{"whitespace", `,"authLevel":" "`, false},
		{"originally public", `,"authLevel":"public"`, true},
		{"originally internal", `,"authLevel":"internal"`, true},
		{"omitted", "", true},
		{"explicitly empty", `,"authLevel":""`, true},
		{"explicit private", `,"authLevel":"private"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.Spec.Config = `{"Entrances":[{"name":"vnc-svc","host":"windows-svc","port":8006` + tc.field + `}]}`
			plan, err := applicationRoute(ns, a, m, r, b)
			if !tc.allow {
				require.ErrorIs(t, err, errPrivateRelease)
				require.Empty(t, desiredEntryNames(plan))
				return
			}
			require.NoError(t, err)
			hosts, found, err := unstructured.NestedStringSlice(plan.business.Object, "spec", "hostnames")
			require.NoError(t, err)
			require.True(t, found)
			require.ElementsMatch(t, r.Spec.HostPatterns, hosts)
			require.Equal(t, []any{entryBackend(ns.Name, "windows-svc", 8006)}, mustHTTPRouteFirstRule(t, plan.business)["backendRefs"])
			require.Equal(t, r.Name+"-l4-authz", plan.auth.GetName())
			auth, found, err := unstructured.NestedMap(plan.policy.Object, "spec", "extAuth")
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, false, auth["failOpen"])
			require.Equal(t, "/api/verify/v2/tenants/alice/receivers/windows-alice/"+r.Name, auth["http"].(map[string]any)["pathOverride"])
		})
	}
	m.Spec.Config = `{"Entrances":[{"name":"vnc-svc","host":"windows-svc","port":3389}]}`
	_, err := applicationRoute(ns, a, m, r, b)
	require.ErrorIs(t, err, errPrivateRelease)
}

func TestApplicationRouteAuthLevelChanges(t *testing.T) {
	ns, a, m, r, b := windowsRouteFixture()
	m.Spec.Config = `{"Entrances":[{"name":"vnc-svc","host":"windows-svc","port":8006}]}`
	original, err := applicationRoute(ns, a, m, r, b)
	require.NoError(t, err)
	for _, level := range []string{"public", "internal", "private"} {
		// Settings stores an override without changing the installed listener.
		a.Spec.Settings = map[string]string{"authLevel": `{"vnc-svc":"` + level + `"}`}
		require.Equal(t, level, a.EffectiveEntrances(b.Owner)[0].AuthLevel)
		plan, err := applicationRoute(ns, a, m, r, b)
		require.NoError(t, err)
		require.Equal(t, original, plan, "settings override %s", level)

		// Older installations can also project the new level into the live entrance.
		a.Spec.Settings = nil
		a.Spec.Entrances[0].AuthLevel = level
		plan, err = applicationRoute(ns, a, m, r, b)
		require.NoError(t, err)
		require.Equal(t, original, plan, "live level %s", level)
	}
	for _, invalid := range []string{"guest", " ", "PRIVATE"} {
		a.Spec.Entrances[0].AuthLevel = invalid
		_, err = applicationRoute(ns, a, m, r, b)
		require.ErrorIs(t, err, errPrivateRelease)
	}
	a.Spec.Entrances[0].AuthLevel = "public"
	for _, change := range []func(*app.Application){
		func(a *app.Application) { a.Spec.Entrances[0].Host = "other" },
		func(a *app.Application) { a.Spec.Entrances[0].Port++ },
		func(a *app.Application) { a.Spec.Entrances = append(a.Spec.Entrances, a.Spec.Entrances[0]) },
		func(a *app.Application) { a.Spec.Owner = "bob" },
	} {
		other := a.DeepCopy()
		change(other)
		_, err = applicationRoute(ns, other, m, r, b)
		require.ErrorIs(t, err, errPrivateRelease)
	}
	restored, err := applicationRoute(ns, a, m, r, b)
	require.NoError(t, err)
	require.Equal(t, original, restored)
}

func TestSharedEntranceAuthLevelOverride(t *testing.T) {
	_, a, _, _, _ := windowsRouteFixture()
	a.Labels = map[string]string{constants.AppSharedLabel: constants.AppSharedTrue}
	cfg := &appcfg.ApplicationConfig{Shared: true, Entrances: a.Spec.Entrances}
	for _, level := range []string{"public", "internal", "private"} {
		a.Spec.UserSettings = map[string]map[string]string{"alice": {"authLevel": `{"vnc-svc":"` + level + `"}`}}
		require.Equal(t, level, a.EffectiveEntrances("alice")[0].AuthLevel)
		require.Equal(t, "private", a.EffectiveEntrances("bob")[0].AuthLevel)
		installed := a.Spec.Entrances[0]
		require.True(t, declaredEntrance(cfg, a, installed))
		require.True(t, needsPrivateReceiver(installed))
	}
}

func TestSharedEntranceAuthLevel(t *testing.T) {
	for _, tc := range []struct {
		declared, live string
		allow          bool
	}{
		{"", "private", true}, {"private", "", true}, {"", "", true},
		{"public", "public", true}, {"internal", "internal", true},
		{"", "public", false}, {"public", "", false}, {"internal", "", false},
		{"", "internal", false}, {"public", "internal", false},
		{" ", "private", false}, {"private", "PRIVATE", false}, {"unknown", "unknown", false},
	} {
		e := app.Entrance{Name: "web", Host: "frontend", Port: 8080, AuthLevel: tc.declared}
		cfg := &appcfg.ApplicationConfig{Shared: true, Entrances: []app.Entrance{e}}
		e.AuthLevel = tc.live
		a := &app.Application{}
		a.Spec.Entrances = []app.Entrance{e}
		require.Equal(t, tc.allow, declaredEntrance(cfg, a, e), "declared=%q live=%q", tc.declared, tc.live)
	}
}

func TestPrivateBindingDefaultAuthLevel(t *testing.T) {
	ctx := t.Context()
	ns := &core.Namespace{}
	ns.Name = "viewer-shared"
	a := &app.Application{}
	a.Name, a.UID, a.Spec.Name = "viewer-shared-viewer", "app", "viewer"
	a.Annotations = map[string]string{access.WorkloadKey: "workload", access.AccountNameKey: "viewer", access.AccountKey: "account"}
	e := app.Entrance{Name: "web", Host: "frontend", Port: 8080}
	r := &srr.SharedRouteRegistry{}
	r.Name, r.Namespace, r.UID, r.Generation = "app-12345678-web", ns.Name, "registry", 1
	r.OwnerReferences = []meta.OwnerReference{*meta.NewControllerRef(a, app.SchemeGroupVersion.WithKind("Application"))}
	r.Spec.RouteMode, r.Spec.EntranceClass = srr.RouteModeGateway, srr.EntranceClassApplication
	r.Spec.Upstream = srr.UpstreamRef{ServiceName: e.Host, Port: e.Port}
	svc := &core.Service{}
	svc.Name, svc.Namespace, svc.UID = e.Host, ns.Name, "service"
	svc.Labels = map[string]string{"app.kubernetes.io/managed-by": "Helm"}
	svc.Annotations = map[string]string{"meta.helm.sh/release-name": a.Spec.Name, "meta.helm.sh/release-namespace": ns.Name}
	svc.Spec.Type, svc.Spec.Selector = core.ServiceTypeClusterIP, map[string]string{"app": "viewer"}

	// A registration made before defaulting may have an empty level.
	base := EntryBinding{Owner: "alice", Backend: backendIdentity{Application: a.UID, Manager: "manager"}}
	legacy := base
	legacy.Registry, legacy.Generation, legacy.ServiceUID = r.Name, r.Generation, svc.UID
	legacy.AccountName, legacy.Backend.Controller, legacy.Backend.Account, legacy.Backend.Listener.Port = "viewer", "workload", "account", e.Port
	raw, err := json.Marshal(legacy)
	require.NoError(t, err)
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "approval", Namespace: entryControl}}
	cm.Data = map[string]string{"registry." + r.Name: string(r.UID), string(r.UID): string(raw)}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(svc, cm).Build()
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(cm), cm))
	pin := func(level string) error {
		e.AuthLevel = level
		return pinPrivate(ctx, c, ns, a, cm, r, e, base)
	}
	require.NoError(t, pin("private"))
	var saved core.ConfigMap
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(cm), &saved))
	var got EntryBinding
	require.NoError(t, json.Unmarshal([]byte(saved.Data[string(r.UID)]), &got))
	legacy.AuthLevel = "private"
	require.Equal(t, legacy, got)
	require.NoError(t, pin(""))
	require.ErrorIs(t, pin("public"), errPrivateRelease)
	require.ErrorIs(t, pin("internal"), errPrivateRelease)
	base.Backend.Manager = "changed"
	require.ErrorIs(t, pin(""), errPrivateRelease)
	base.Backend.Manager = "manager"
	require.NoError(t, pin("private"))
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(cm), cm))
	require.Equal(t, saved.ResourceVersion, cm.ResourceVersion, "equivalent levels must not rewrite the binding")
	cm.Data[string(r.UID)] = `{"Unknown":"unexpected",` + saved.Data[string(r.UID)][1:]
	require.ErrorIs(t, pin(""), errPrivateRelease)
}
