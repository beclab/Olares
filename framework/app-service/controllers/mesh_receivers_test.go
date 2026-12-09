package controllers

import (
	"reflect"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMeshReceiversFollowServicesAndEntrancesWithoutRouteAPI(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{core.AddToScheme, netv1.AddToScheme, app.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	namespace := func(name string) *core.Namespace {
		return &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name, Labels: map[string]string{constants.ApplicationNameLabel: "demo", constants.ApplicationInstallUserLabel: "alice"}}}
	}
	service := func(ns, name, workload string, port, target int32) *core.Service {
		return &core.Service{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: name, UID: types.UID(ns + "-" + name)}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": workload}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: port, TargetPort: intstr.FromInt32(target)}}}}
	}
	proxy := service("user-system-alice", "authelia-backend", "systemserver", 9091, 9091)
	auth := service("os-framework", "authelia-backend", "authelia-backend", 9091, 9091)
	web := service("custom-app-ns", "web", "demo", 80, 8080)
	wizard := service("user-space-alice", "wizard", "wizard", 80, 80)
	bob := service("user-space-bob", "web", "demo", 80, 8080)
	appObj := &app.Application{ObjectMeta: meta.ObjectMeta{Name: "demo", Annotations: map[string]string{gateway.AnnotationRouteMode: gateway.AnnotationRouteModeGateway}},
		Spec: app.ApplicationSpec{Name: "demo", Owner: "alice", Namespace: web.Namespace, Entrances: []app.Entrance{{Name: "first", Host: "web", Port: 80}, {Name: "alias", Host: "web", Port: 80}}}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(namespace(web.Namespace), namespace(bob.Namespace), namespace(proxy.Namespace), namespace(auth.Namespace), namespace(wizard.Namespace), proxy, auth, wizard, web, bob).Build()
	sync := func(count int) {
		t.Helper()
		if err := (&NetworkPolicyReconciler{}).SyncMeshReceivers(ctx, c); err != nil {
			t.Fatal(err)
		}
		var all netv1.NetworkPolicyList
		if err := c.List(ctx, &all); err != nil || len(all.Items) != count {
			t.Fatalf("receiver count %d want %d: %v", len(all.Items), count, err)
		}
		for _, p := range all.Items {
			if len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != netv1.PolicyTypeIngress || len(p.Spec.Egress) != 0 || len(p.OwnerReferences) != 1 || p.OwnerReferences[0].Kind != "Service" || p.OwnerReferences[0].BlockOwnerDeletion != nil {
				t.Fatalf("unexpected receiver contract %v", p)
			}
		}
	}
	get := func(ns, name string) *netv1.NetworkPolicy {
		t.Helper()
		var p netv1.NetworkPolicy
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &p); err != nil {
			t.Fatal(err)
		}
		return &p
	}
	sync(3) // The login backend is reachable before any application or wizard endpoint is ready.
	login := get(auth.Namespace, "mesh-auth-from-user-system-alice")
	from := login.Spec.Ingress[0].From[0]
	if from.NamespaceSelector.MatchLabels[core.LabelMetadataName] != proxy.Namespace || from.PodSelector.MatchLabels["app"] != "systemserver" || from.PodSelector.MatchLabels["linkerd.io/control-plane-ns"] != "os-mesh" {
		t.Fatal(from)
	}
	if err := c.Create(ctx, appObj); err != nil {
		t.Fatal(err)
	}
	sync(4)
	entry := get(web.Namespace, "mesh-entry-web-80")
	rule := entry.Spec.Ingress[0]
	if rule.From[0].NamespaceSelector.MatchLabels[core.LabelMetadataName] != "os-gateway" || rule.From[0].PodSelector.MatchLabels["gateway.envoyproxy.io/owning-gateway-name"] != "app-gateway" || len(rule.Ports) != 2 || rule.Ports[0].Port.IntVal != 4143 || rule.Ports[1].Port.IntVal != 8080 || entry.Spec.PodSelector.MatchLabels["app"] != "demo" {
		t.Fatal(entry.Spec)
	}
	appObj.Spec.Entrances = appObj.Spec.Entrances[1:]
	if err := c.Update(ctx, appObj); err != nil {
		t.Fatal(err)
	}
	sync(4)
	if get(web.Namespace, entry.Name).ResourceVersion != entry.ResourceVersion {
		t.Fatal("removing one alias rewrote its shared receiver")
	}
	entry.Spec.Ingress[0].From = nil
	if err := c.Update(ctx, entry); err != nil {
		t.Fatal(err)
	}
	sync(4)
	if len(get(web.Namespace, entry.Name).Spec.Ingress[0].From) != 1 {
		t.Fatal("caller drift was not repaired")
	}
	appObj.Spec.Namespace = bob.Namespace
	if err := c.Update(ctx, appObj); err != nil {
		t.Fatal(err)
	}
	sync(3)
	for _, ns := range []string{bob.Namespace, web.Namespace} {
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: entry.Name}, entry); !apierrors.IsNotFound(err) {
			t.Fatalf("unauthorized or revoked receiver %s: %v", ns, err)
		}
	}
	if err := c.Delete(ctx, proxy); err != nil {
		t.Fatal(err)
	}
	sync(1)
	if err := c.Get(ctx, client.ObjectKeyFromObject(login), login); !apierrors.IsNotFound(err) {
		t.Fatal("revoked tenant still has Auth ingress")
	}
	if get(wizard.Namespace, "mesh-entry-wizard-80").Labels[catalog.OwnerLabel] != catalog.Owner {
		t.Fatal("unrelated wizard grant changed")
	}
}

func TestSharedReceiversBelongToTheirInstalledApplication(t *testing.T) {
	namespaces := core.NamespaceList{}
	services := core.ServiceList{}
	apps := app.ApplicationList{}
	for _, name := range []string{"notes", "photos"} {
		ns := name + "-alice"
		namespaces.Items = append(namespaces.Items, core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, Labels: map[string]string{constants.ApplicationNameLabel: name, constants.ApplicationInstallUserLabel: "alice"}}})
		apps.Items = append(apps.Items, app.Application{ObjectMeta: meta.ObjectMeta{Annotations: map[string]string{gateway.AnnotationRouteMode: "gateway"}}, Spec: app.ApplicationSpec{Name: name, Owner: "alice", Namespace: ns, SharedEntrances: []app.Entrance{{Name: "web", Host: "web", Port: 80}}}})
	}
	add := func(ns, appName string) client.ObjectKey {
		namespaces.Items = append(namespaces.Items, core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, Labels: map[string]string{constants.NamespaceSharedLabel: "true", constants.ApplicationNameLabel: appName}}})
		services.Items = append(services.Items, core.Service{ObjectMeta: meta.ObjectMeta{Name: "web", Namespace: ns, UID: types.UID(ns)}, Spec: core.ServiceSpec{Selector: map[string]string{"app": appName}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: 80}}}})
		return client.ObjectKey{Namespace: ns, Name: "mesh-entry-web-80"}
	}
	notes := add("notes-api-shared", "notes")
	photos := add("photos-api-shared", "photos")
	foreign := add("files-api-shared", "files")
	check := func(want ...client.ObjectKey) {
		t.Helper()
		got, err := desiredMeshReceivers(t.Context(), fake.NewClientBuilder().Build(), &namespaces, &services, &apps, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) || got[foreign] != nil {
			t.Fatalf("unexpected receiver set: %v", got)
		}
		for _, k := range want {
			if got[k] == nil {
				t.Fatalf("missing %s", k)
			}
		}
	}
	check(notes, photos)
	add("notes-other-shared", "notes")
	check(photos)
}

func TestRetiredAuthReceiversFollowTheNativeServices(t *testing.T) {
	const tenant = "user-space-alice"
	scheme := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{core.AddToScheme, netv1.AddToScheme, app.AddToScheme} {
		if err := register(scheme); err != nil {
			t.Fatal(err)
		}
	}
	space := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: tenant, UID: "alice-space", Labels: map[string]string{"bytetrade.io/ns-owner": "alice", "bytetrade.io/ns-type": "user-space"}}}
	framework := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-framework"}}
	system := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-system-alice"}}
	service := func(ns, name, target string, port int32) *core.Service {
		return &core.Service{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns, UID: types.UID(ns + name)},
			Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": target},
				Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: port, TargetPort: intstr.FromInt32(port)}}}}
	}
	proxy := service(system.Name, "authelia-backend", "systemserver", 9091)
	auth := service(framework.Name, "authelia-backend", "authelia-backend", 9091)
	verify := service(framework.Name, "authelia-entry-verify", "authelia-backend", 9092)
	alias := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "authelia-backend-svc", Namespace: tenant},
		Spec: core.ServiceSpec{Type: core.ServiceTypeExternalName, ExternalName: "authelia-backend.os-framework.svc.cluster.local"}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(space, framework, system, alias, auth, verify, proxy).Build()
	controller := NetworkPolicyReconciler{RetireTenantProxy: true}
	check := func(wantLogin, wantVerify bool) {
		t.Helper()
		if err := controller.SyncMeshReceivers(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{"mesh-auth-from-user-space-alice": wantLogin,
			"mesh-entry-authelia-entry-verify-9092": wantVerify, "mesh-auth-from-user-system-alice": false} {
			var p netv1.NetworkPolicy
			err := c.Get(t.Context(), client.ObjectKey{Namespace: framework.Name, Name: name}, &p)
			if (want && err != nil) || (!want && !apierrors.IsNotFound(err)) {
				t.Fatalf("receiver %s present=%t: %v", name, want, err)
			}
			if want && name == "mesh-auth-from-user-space-alice" {
				rule := p.Spec.Ingress[0]
				peer := rule.From[0]
				if len(rule.From) != 1 || peer.NamespaceSelector.MatchLabels[core.LabelMetadataName] != tenant ||
					peer.PodSelector.MatchLabels["linkerd.io/control-plane-ns"] != "os-mesh" ||
					!reflect.DeepEqual(peer.PodSelector.MatchExpressions, []meta.LabelSelectorRequirement{{Key: "app", Operator: meta.LabelSelectorOpIn, Values: []string{"authelia", "wizard"}}}) ||
					len(rule.Ports) != 2 || rule.Ports[0].Port.IntVal != 4143 || rule.Ports[1].Port.IntVal != 9091 || p.Labels[catalog.BFLNamespaceUIDLabel] != string(space.UID) {
					t.Fatalf("unexpected login grant: %+v", p.Spec)
				}
			}
		}
	}
	check(true, true)
	alias.Spec.ExternalName = "authelia-backend.user-system-bob.svc.cluster.local"
	if err := c.Update(t.Context(), alias); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	alias.Spec.ExternalName = "authelia-backend.os-framework.svc.cluster.local"
	if err := c.Update(t.Context(), alias); err != nil {
		t.Fatal(err)
	}
	verify.Spec.Ports[0].TargetPort = intstr.FromInt32(9091)
	if err := c.Update(t.Context(), verify); err != nil {
		t.Fatal(err)
	}
	check(true, false)
}

func TestNamedReceiverRevokesAndRecoversWithoutARoute(t *testing.T) {
	ctx := t.Context()
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-alice"}}
	svc := &core.Service{ObjectMeta: meta.ObjectMeta{Namespace: ns.Name, Name: "wizard", UID: "wizard-svc"}, Spec: core.ServiceSpec{Selector: map[string]string{"app": "wizard"}, Ports: []core.ServicePort{{Port: 80, TargetPort: intstr.FromString("web"), Protocol: core.ProtocolTCP}}}}
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "wizard", Namespace: ns.Name, UID: "wizard-pod", Labels: map[string]string{"app": "wizard", "linkerd.io/control-plane-ns": "os-mesh"}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "wizard", Ports: []core.ContainerPort{{Name: "web", Protocol: core.ProtocolTCP, ContainerPort: 8080}}}}}}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{core.AddToScheme, netv1.AddToScheme, app.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ns, svc).Build()
	check := func(port int32) {
		t.Helper()
		if err := (&NetworkPolicyReconciler{}).SyncMeshReceivers(ctx, c); err != nil {
			t.Fatal(err)
		}
		var policy netv1.NetworkPolicy
		err := c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: "mesh-entry-wizard-80"}, &policy)
		if port == 0 {
			if !apierrors.IsNotFound(err) {
				t.Fatalf("stale policy: err=%v spec=%+v", err, policy.Spec)
			}
			return
		}
		if err != nil || len(policy.Spec.Ingress) != 1 || *policy.Spec.Ingress[0].Ports[1].Port != intstr.FromInt32(port) {
			t.Fatalf("port %d: %+v, %v", port, policy.Spec, err)
		}
	}
	check(0)
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	check(8080)
	if err := c.Delete(ctx, pod); err != nil {
		t.Fatal(err)
	}
	pod.ResourceVersion = ""
	pod.UID = "replacement"
	pod.Spec.Containers[0].Ports[0].ContainerPort = 4191
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	check(0)
	if err := c.Delete(ctx, pod); err != nil {
		t.Fatal(err)
	}
	pod.ResourceVersion = ""
	pod.UID = "restored"
	pod.Spec.Containers[0].Ports[0].ContainerPort = 8090
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	check(8090)
}
