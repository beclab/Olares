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
		{"unresolved named target", func(s *core.Service) { s.Spec.Ports[0].TargetPort = intstr.FromString("web") }, false},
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

func TestNamedReceiverPinsOnlyAnUnambiguousWorkloadPort(t *testing.T) {
	s := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "web", Namespace: "notes", UID: "service"}, Spec: core.ServiceSpec{Selector: map[string]string{"app": "notes"}, Ports: []core.ServicePort{{Port: 80, TargetPort: intstr.FromString("web"), Protocol: core.ProtocolTCP}}}}
	pod := func(name string, port int32) core.Pod {
		return core.Pod{ObjectMeta: meta.ObjectMeta{Name: name, UID: "pod", Namespace: s.Namespace, Labels: map[string]string{"app": "notes", "linkerd.io/control-plane-ns": "os-mesh"}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "notes", Ports: []core.ContainerPort{{Name: "web", ContainerPort: port, Protocol: core.ProtocolTCP}}}}}}
	}
	check := func(want int32, pods ...core.Pod) {
		t.Helper()
		p := GatewayReceiver(s, 80, pods...)
		if want == 0 {
			if p != nil {
				t.Fatalf("invalid named port projected: %+v", p.Spec)
			}
			return
		}
		if p == nil || p.Spec.Ingress[0].Ports[1].Port == nil || *p.Spec.Ingress[0].Ports[1].Port != intstr.FromInt32(want) {
			t.Fatalf("expected numeric workload port %d, got %+v", want, p)
		}
	}
	good := pod("good", 8080)
	check(0)
	check(8080, good, pod("second", 8080))
	check(0, good, pod("different", 8090))
	for _, n := range []int32{3389, 4140, 4143, 4190, 4191, 0, 65536} {
		check(0, good, pod("reserved", n))
	}
	foreign := pod("foreign", 4191)
	foreign.Namespace = "other"
	check(8080, good, foreign)
	different := pod("different-app", 4191)
	different.Labels["app"] = "other"
	check(8080, good, different)
	proxy := pod("proxy", 8080)
	proxy.Spec.Containers[0].Name = "linkerd-proxy"
	check(0, proxy)
	host := pod("host", 8080)
	host.Spec.HostNetwork = true
	check(0, host)
	udp := pod("udp", 8080)
	udp.Spec.Containers[0].Ports[0].Protocol = core.ProtocolUDP
	check(0, udp)
	init := pod("init", 8080)
	init.Spec.InitContainers = init.Spec.Containers
	init.Spec.Containers = nil
	check(0, init)
	always := core.ContainerRestartPolicyAlways
	init.Spec.InitContainers[0].RestartPolicy = &always
	check(8080, init)
}
