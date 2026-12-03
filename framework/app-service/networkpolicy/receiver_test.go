package networkpolicy

import (
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestEntryReceiverValidatesServiceAndDestination(t *testing.T) {
	s := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "web", Namespace: "demo-alice", UID: "web"}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": "demo"}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: 80, TargetPort: intstr.FromInt32(8080)}}}}
	for _, tc := range []struct {
		name   string
		change func(*core.Service)
		want   bool
	}{
		{"valid", func(*core.Service) {}, true},
		{"defaulted target", func(s *core.Service) { s.Spec.Ports[0].TargetPort = intstr.IntOrString{} }, true},
		{"named target", func(s *core.Service) { s.Spec.Ports[0].TargetPort = intstr.FromString("web") }, true},
		{"terminating", func(s *core.Service) { now := meta.Now(); s.DeletionTimestamp = &now }, false},
		{"missing UID", func(s *core.Service) { s.UID = "" }, false},
		{"external name", func(s *core.Service) { s.Spec.Type = core.ServiceTypeExternalName }, false},
		{"selectorless", func(s *core.Service) { s.Spec.Selector = nil }, false},
		{"foreign mesh", func(s *core.Service) { s.Spec.Selector["linkerd.io/control-plane-ns"] = "other" }, false},
		{"UDP", func(s *core.Service) { s.Spec.Ports[0].Protocol = core.ProtocolUDP }, false},
		{"sidecar admin", func(s *core.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt32(4191) }, false},
		{"reserved name", func(s *core.Service) { s.Spec.Ports[0].TargetPort = intstr.FromString("linkerd-admin") }, false},
		{"invalid port", func(s *core.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt32(65536) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := s.DeepCopy()
			tc.change(svc)
			got := GatewayReceiver(svc, 80)
			if (got != nil) != tc.want {
				t.Fatal(got)
			}
			if got != nil {
				if got.Spec.PodSelector.MatchLabels["linkerd.io/control-plane-ns"] != "os-mesh" || len(svc.Spec.Selector) != 1 {
					t.Fatal("mesh selector was missing or mutated the Service")
				}
				if len(got.Spec.Ingress) != 1 || len(got.Spec.Ingress[0].From) != 1 || len(got.Spec.Ingress[0].Ports) != 2 || len(got.Spec.Egress) != 0 {
					t.Fatal(got.Spec)
				}
			}
		})
	}
}
func TestAuthReceiverBindsOnlyTheTenantProxyAndLoginPort(t *testing.T) {
	auth := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "authelia-backend", Namespace: "os-framework", UID: "auth"}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": "authelia-backend"}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: 9091, TargetPort: intstr.FromInt32(9091)}}}}
	for _, ns := range []string{"user-system-", "user-space-alice", "os-gateway", "other", "user-system-Bad"} {
		if AuthReceiver(auth, ns) != nil {
			t.Fatal(ns)
		}
	}
	p := AuthReceiver(auth, "user-system-alice")
	if p == nil {
		t.Fatal("missing Auth receiver")
	}
	peer := p.Spec.Ingress[0].From[0]
	if peer.NamespaceSelector.MatchLabels[core.LabelMetadataName] != "user-system-alice" || peer.PodSelector.MatchLabels["app"] != "systemserver" || p.Spec.Ingress[0].Ports[1].Port.IntVal != 9091 {
		t.Fatal(p.Spec)
	}
	proxy := auth.DeepCopy()
	proxy.Namespace = "user-system-alice"
	proxy.Spec.Selector["app"] = "systemserver"
	if !IsTenantAuthProxy(proxy) || IsTenantAuthProxy(auth) {
		t.Fatal("proxy identity mismatch")
	}
	auth.Spec.Ports[0].TargetPort = intstr.FromInt32(9092)
	if AuthReceiver(auth, proxy.Namespace) != nil {
		t.Fatal("native port admitted")
	}
}
