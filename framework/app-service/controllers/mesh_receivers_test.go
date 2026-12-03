package controllers

import (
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
		if err := SyncMeshReceivers(ctx, c); err != nil {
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
