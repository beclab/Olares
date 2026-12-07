package security

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestGatewayBootstrapScopesDiscoveryAndValidatesControllerVIP(t *testing.T) {
	controller := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "os-gateway", Name: "envoy-gateway"},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.24",
			Selector: maps.Clone(envoyControllerPods),
			Ports:    []corev1.ServicePort{{Port: 18000, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(18000)}}}}
	for _, mode := range []string{"valid", "missing", "foreign-selector", "wrong-port", "deleting"} {
		t.Run(mode, func(t *testing.T) {
			svc := controller.DeepCopy()
			switch mode {
			case "missing":
				svc = nil
			case "foreign-selector":
				svc.Spec.Selector = map[string]string{"app": "other"}
			case "wrong-port":
				svc.Spec.Ports[0].TargetPort = intstr.FromInt(18001)
			case "deleting":
				now := metav1.Now()
				svc.DeletionTimestamp = &now
			}
			rules := GatewayBootstrapEgressRules(nil, svc)
			wantCount := 4
			if mode == "valid" {
				wantCount = 5
			}
			if len(rules) != wantCount {
				t.Fatalf("unexpected bootstrap grants: %+v", rules)
			}
			dns := rules[0]
			if len(dns.To) != 1 || dns.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "kube-system" ||
				!reflect.DeepEqual(dns.To[0].PodSelector.MatchLabels, map[string]string{"k8s-app": "kube-dns"}) ||
				!reflect.DeepEqual(dns.Ports, []netv1.NetworkPolicyPort{tcpPort(53), udpPort(53)}) {
				t.Fatalf("DNS grant escaped CoreDNS: %+v", dns)
			}
			for i, target := range []struct {
				component string
				ports     []netv1.NetworkPolicyPort
			}{
				{"identity", []netv1.NetworkPolicyPort{tcpPort(8080)}},
				{"destination", []netv1.NetworkPolicyPort{tcpPort(8086), tcpPort(8090)}},
			} {
				mesh := rules[i+1]
				if len(mesh.To) != 1 || mesh.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "os-mesh" ||
					mesh.To[0].PodSelector == nil || mesh.To[0].PodSelector.MatchLabels["linkerd.io/control-plane-component"] != target.component ||
					!reflect.DeepEqual(mesh.Ports, target.ports) {
					t.Fatalf("unexpected mesh control-plane grant: %+v", mesh)
				}
			}
			xds := rules[3]
			if len(xds.To) != 1 || xds.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "os-gateway" ||
				!reflect.DeepEqual(xds.To[0].PodSelector.MatchLabels, envoyControllerPods) ||
				!reflect.DeepEqual(xds.Ports, []netv1.NetworkPolicyPort{tcpPort(18000)}) {
				t.Fatalf("xDS grant escaped its native controller: %+v", xds)
			}
			if mode == "valid" && (rules[4].To[0].IPBlock.CIDR != "10.96.0.24/32" ||
				!reflect.DeepEqual(rules[4].Ports, []netv1.NetworkPolicyPort{tcpPort(18000)})) {
				t.Fatalf("controller VIP grant widened: %+v", rules[4])
			}
		})
	}
}

func TestDesktopReadinessTrafficIsScopedToMeshedAppServiceAndEntry(t *testing.T) {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "os-gateway", Name: "app-gateway-l4-mtls"},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.24", Selector: gatewayDataPlanePods("app-gateway"),
			Ports: []corev1.ServicePort{{Port: 8443, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(8443)}, {Port: 9444, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(9444)}}}}
	for _, port := range []int32{8443, 9444} {
		flowName := "entry"
		if port == 9444 {
			flowName = "authz"
		}
		for _, ns := range []string{"os-framework", "os-gateway"} {
			policies := BuildPlatformTrafficPolicies(ns, map[types.NamespacedName]*corev1.Service{{Namespace: svc.Namespace, Name: svc.Name}: svc})
			found := false
			for _, p := range policies {
				if p.Name != "olares-platform-app-service-"+flowName+"-readiness-egress" && p.Name != "olares-platform-app-service-"+flowName+"-readiness-ingress" {
					continue
				}
				found = true
				if !IsTrafficGroupManagedNP(&p) {
					t.Fatal("readiness grant is not protected from the legacy sweep")
				}
				if ns == "os-framework" {
					if !reflect.DeepEqual(p.Spec.PodSelector.MatchLabels, map[string]string{"tier": "app-service", "linkerd.io/control-plane-ns": "os-mesh"}) ||
						len(p.Spec.Egress) != 2 || !reflect.DeepEqual(p.Spec.Egress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(port), tcpPort(4143)}) ||
						p.Spec.Egress[0].To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "os-gateway" ||
						p.Spec.Egress[0].To[0].PodSelector.MatchLabels["gateway.envoyproxy.io/owning-gateway-name"] != "app-gateway" {
						t.Fatalf("readiness source or destination widened: %+v", p.Spec)
					}
				} else if len(p.Spec.Ingress) != 1 || p.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "os-framework" ||
					!reflect.DeepEqual(p.Spec.Ingress[0].From[0].PodSelector.MatchLabels, map[string]string{"tier": "app-service", "linkerd.io/control-plane-ns": "os-mesh"}) {
					t.Fatalf("readiness ingress trusts another caller: %+v", p.Spec)
				}
			}
			if !found {
				t.Fatal("missing readiness peer policy", ns, port)
			}
		}
	}
}

func TestPlatformTrafficUsesPairedServiceAndTargetPorts(t *testing.T) {
	key := types.NamespacedName{Namespace: "os-platform", Name: "redis-cluster-proxy"}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.23",
			Selector: map[string]string{"app": "kvrocks", "app.kubernetes.io/name": "kvrocks"},
			Ports:    []corev1.ServicePort{{Port: 6379, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(6666)}},
		},
	}
	services := map[types.NamespacedName]*corev1.Service{key: svc}
	lookup := func(namespace, name string) netv1.NetworkPolicy {
		t.Helper()
		for _, policy := range BuildPlatformTrafficPolicies(namespace, services) {
			if policy.Name == name {
				return policy
			}
		}
		t.Fatalf("missing %s/%s", namespace, name)
		return netv1.NetworkPolicy{}
	}
	out := lookup("os-protected", "olares-platform-infisical-kvrocks-egress")
	in := lookup("os-platform", "olares-platform-infisical-kvrocks-ingress")
	if len(out.Spec.Egress) != 2 || !reflect.DeepEqual(out.Spec.PodSelector.MatchLabels, map[string]string{"app": "infisical"}) ||
		!reflect.DeepEqual(out.Spec.Egress[0].To, []netv1.NetworkPolicyPeer{platformPeer("os-platform", svc.Spec.Selector)}) ||
		!reflect.DeepEqual(out.Spec.Egress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(6666)}) ||
		!reflect.DeepEqual(out.Spec.Egress[1].To, []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.96.0.23/32"}}}) ||
		!reflect.DeepEqual(out.Spec.Egress[1].Ports, []netv1.NetworkPolicyPort{tcpPort(6379)}) {
		t.Fatalf("unexpected Redis egress: %+v", out.Spec)
	}
	if len(in.Spec.Ingress) != 1 || !reflect.DeepEqual(in.Spec.PodSelector.MatchLabels, svc.Spec.Selector) ||
		!reflect.DeepEqual(in.Spec.Ingress[0].From, []netv1.NetworkPolicyPeer{platformPeer("os-protected", map[string]string{"app": "infisical"})}) ||
		!reflect.DeepEqual(in.Spec.Ingress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(6666)}) {
		t.Fatalf("unexpected Redis ingress: %+v", in.Spec)
	}
	if !IsTrafficGroupManagedNP(&out) || !IsTrafficGroupManagedNP(&in) {
		t.Fatal("legacy sweep would prune platform policies")
	}
	fsnotifyCallers := map[string]string{
		"fsnotify-kvrocks":        "jfsnotify-proxy",
		"fsnotify-daemon-kvrocks": "jfsnotify-daemon",
	}
	for flow, app := range fsnotifyCallers {
		caller := map[string]string{"app": app}
		out := lookup(key.Namespace, "olares-platform-"+flow+"-egress")
		in := lookup(key.Namespace, "olares-platform-"+flow+"-ingress")
		RestrictPlatformHTTPIngress(&in)
		wantEgress := []netv1.NetworkPolicyEgressRule{
			{To: []netv1.NetworkPolicyPeer{platformPeer(key.Namespace, svc.Spec.Selector)}, Ports: []netv1.NetworkPolicyPort{tcpPort(6666)}},
			{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.96.0.23/32"}}}, Ports: []netv1.NetworkPolicyPort{tcpPort(6379)}},
		}
		wantIngress := []netv1.NetworkPolicyIngressRule{{
			From:  []netv1.NetworkPolicyPeer{platformPeer(key.Namespace, caller)},
			Ports: []netv1.NetworkPolicyPort{tcpPort(6666)},
		}}
		if !IsTrafficGroupManagedNP(&out) || !IsTrafficGroupManagedNP(&in) ||
			!reflect.DeepEqual(out.Spec.PodSelector, metav1.LabelSelector{MatchLabels: caller}) || !reflect.DeepEqual(out.Spec.Egress, wantEgress) ||
			!reflect.DeepEqual(in.Spec.PodSelector, metav1.LabelSelector{MatchLabels: svc.Spec.Selector}) || !reflect.DeepEqual(in.Spec.Ingress, wantIngress) {
			t.Fatalf("%s Redis policy is not restricted to the verified Kvrocks mapping: egress=%+v ingress=%+v", app, out.Spec, in.Spec)
		}
	}
	if got := PlatformTrafficNamespaces(key); !reflect.DeepEqual(got, []string{"os-protected", "os-platform", "os-framework"}) {
		t.Fatalf("service changes enqueue %v", got)
	}
	wrongPort := svc.DeepCopy()
	wrongPort.Spec.Ports[0].TargetPort = intstr.FromInt(17170)
	wrongSelector := svc.DeepCopy()
	wrongSelector.Spec.Selector = map[string]string{"app": "lldap"}
	external := svc.DeepCopy()
	external.Spec.Type = corev1.ServiceTypeExternalName
	for _, changed := range []*corev1.Service{nil, wrongPort, wrongSelector, external} {
		services[key] = changed
		if len(lookup("os-protected", out.Name).Spec.Egress) != 0 || len(lookup("os-platform", in.Name).Spec.Ingress) != 0 {
			t.Fatal("missing or changed Service generated a grant")
		}
		for flow := range fsnotifyCallers {
			if len(lookup(key.Namespace, "olares-platform-"+flow+"-egress").Spec.Egress) != 0 ||
				len(lookup(key.Namespace, "olares-platform-"+flow+"-ingress").Spec.Ingress) != 0 {
				t.Fatalf("missing or changed Service generated a grant for %s", flow)
			}
		}
	}
}

func TestFilesFSNotifyUsesOnlyVerifiedNativeTCP(t *testing.T) {
	const sourceNS, targetNS = "os-framework", "os-platform"
	key := types.NamespacedName{Namespace: targetNS, Name: "fsnotify-svc"}
	source := map[string]string{"app": "files", "traffic.olares.io/platform-mesh": "true", platformMeshControlPlaneLabel: MeshControlPlaneNamespace}
	target := map[string]string{"app": "jfsnotify-proxy"}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.233.1.13", Selector: target,
			Ports: []corev1.ServicePort{{Port: 5079, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(5079)}}},
	}
	active := []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Namespace: sourceNS, Labels: source}}}
	if !slices.Contains(PlatformTrafficServices(sourceNS), key) || !slices.Contains(PlatformTrafficServices(targetNS), key) ||
		!reflect.DeepEqual(PlatformTrafficNamespaces(key), []string{sourceNS, targetNS}) ||
		slices.Contains(ActivePlatformTrafficServices(sourceNS, active), key) {
		t.Fatal("FSNotify Service drift must refresh both sides without gating non-JuiceFS installations")
	}
	find := func(namespace, name string, svc *corev1.Service) netv1.NetworkPolicy {
		t.Helper()
		for _, policy := range BuildPlatformTrafficPolicies(namespace, map[types.NamespacedName]*corev1.Service{key: svc}) {
			if policy.Name == name {
				return policy
			}
		}
		t.Fatalf("missing policy %s/%s", namespace, name)
		return netv1.NetworkPolicy{}
	}
	ingress := find(targetNS, "olares-platform-files-fsnotify-ingress", service)
	RestrictPlatformHTTPIngress(&ingress)
	egress := find(sourceNS, "olares-platform-files-fsnotify-egress", service)
	if !IsTrafficGroupManagedNP(&ingress) || !IsTrafficGroupManagedNP(&egress) {
		t.Fatal("Files notification rules must survive the legacy sweep")
	}
	destination := metav1.LabelSelector{MatchLabels: target, MatchExpressions: []metav1.LabelSelectorRequirement{
		{Key: platformMeshControlPlaneLabel, Operator: metav1.LabelSelectorOpDoesNotExist},
	}}
	to := platformPeer(targetNS, target)
	to.PodSelector = &destination
	if !reflect.DeepEqual(ingress.Spec.PodSelector, destination) || !reflect.DeepEqual(ingress.Spec.Ingress, []netv1.NetworkPolicyIngressRule{{
		From: []netv1.NetworkPolicyPeer{platformPeer(sourceNS, source)}, Ports: []netv1.NetworkPolicyPort{tcpPort(5079)},
	}}) || !reflect.DeepEqual(egress.Spec.PodSelector.MatchLabels, source) || !reflect.DeepEqual(egress.Spec.Egress, []netv1.NetworkPolicyEgressRule{{
		To: []netv1.NetworkPolicyPeer{to}, Ports: []netv1.NetworkPolicyPort{tcpPort(5079)},
	}}) {
		t.Fatalf("Files notification rule grants another path: ingress=%+v egress=%+v", ingress.Spec, egress.Spec)
	}
	for name, mutate := range map[string]func(*corev1.Service){
		"headless": func(s *corev1.Service) { s.Spec.ClusterIP = corev1.ClusterIPNone },
		"foreign":  func(s *corev1.Service) { s.Spec.Selector["app"] = "other" },
		"port":     func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt(5080) },
		"protocol": func(s *corev1.Service) {
			http := "http"
			s.Spec.Ports[0].AppProtocol = &http
		},
	} {
		changed := service.DeepCopy()
		mutate(changed)
		if len(find(targetNS, ingress.Name, changed).Spec.Ingress) != 0 || len(find(sourceNS, egress.Name, changed).Spec.Egress) != 0 {
			t.Errorf("%s Service drift retained a Files notification grant", name)
		}
	}
}

func TestMonitoringFlowsKeepOnlyVerifiedInfrastructurePorts(t *testing.T) {
	tests := []struct {
		name                 string
		source               platformWorkload
		key                  types.NamespacedName
		target, serviceMatch map[string]string
		servicePort, podPort int32
		targetPort           intstr.IntOrString
		headless             bool
	}{
		{monitoringKubeSphereFlowName, platformMonitoring, kubeSphereAPI, kubeSphereAPIPods, kubeSphereAPIPods, 80, 9090, intstr.FromInt(9090), false},
		{appServiceKubeSphereFlowName, entryProbeCaller, kubeSphereAPI, kubeSphereAPIPods, kubeSphereAPIPods, 80, 9090, intstr.FromInt(9090), false},
		{kubeSpherePrometheusFlowName, platformWorkload{kubeSphereAPI.Namespace, kubeSphereAPIPods}, prometheusService, prometheusPods,
			map[string]string{"app.kubernetes.io/name": "prometheus"}, 9090, 9090, intstr.FromString("web"), true},
		{appServicePrometheusFlowName, entryProbeCaller, prometheusService, prometheusPods,
			map[string]string{"app.kubernetes.io/name": "prometheus"}, 9090, 9090, intstr.FromString("web"), true},
		{prometheusKubeStateMainFlowName, platformWorkload{prometheusService.Namespace, prometheusPods}, kubeStateMetricsService,
			kubeStateMetricsPods, kubeStateMetricsPods, 8443, 8443, intstr.FromString("https-main"), true},
		{prometheusKubeStateSelfFlowName, platformWorkload{prometheusService.Namespace, prometheusPods}, kubeStateMetricsService,
			kubeStateMetricsPods, kubeStateMetricsPods, 9443, 9443, intstr.FromString("https-self"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Namespace: tt.key.Namespace, Name: tt.key.Name},
				Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.233.1.52", Selector: maps.Clone(tt.serviceMatch),
					Ports: []corev1.ServicePort{{Port: tt.servicePort, Protocol: corev1.ProtocolTCP, TargetPort: tt.targetPort}}},
			}
			if tt.headless {
				service.Spec.ClusterIP = corev1.ClusterIPNone
			}
			namespaces := PlatformTrafficNamespaces(tt.key)
			if !slices.Contains(namespaces, tt.key.Namespace) || !slices.Contains(namespaces, tt.source.namespace) {
				t.Fatalf("Service drift will not refresh both sides: %v", namespaces)
			}
			find := func(namespace, suffix string, svc *corev1.Service) netv1.NetworkPolicy {
				t.Helper()
				prefix := "olares-platform-" + tt.name
				for _, p := range BuildPlatformTrafficPolicies(namespace, map[types.NamespacedName]*corev1.Service{tt.key: svc}) {
					if p.Name == prefix+suffix {
						RestrictPlatformHTTPIngress(&p)
						return p
					}
				}
				t.Fatalf("missing %s/%s%s", namespace, prefix, suffix)
				return netv1.NetworkPolicy{}
			}
			ingress := find(tt.key.Namespace, "-ingress", service)
			egress := find(tt.source.namespace, "-egress", service)
			target := metav1.LabelSelector{MatchLabels: tt.target, MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: platformMeshControlPlaneLabel, Operator: metav1.LabelSelectorOpDoesNotExist},
			}}
			port := []netv1.NetworkPolicyPort{tcpPort(tt.podPort)}
			wantIngress := []netv1.NetworkPolicyIngressRule{{
				From: []netv1.NetworkPolicyPeer{platformPeer(tt.source.namespace, tt.source.selector)}, Ports: port,
			}}
			peer := platformPeer(tt.key.Namespace, tt.target)
			peer.PodSelector = &target
			wantEgress := []netv1.NetworkPolicyEgressRule{{To: []netv1.NetworkPolicyPeer{peer}, Ports: port}}
			if !tt.headless {
				wantEgress = append(wantEgress, netv1.NetworkPolicyEgressRule{
					To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.233.1.52/32"}}}, Ports: []netv1.NetworkPolicyPort{tcpPort(tt.servicePort)},
				})
			}
			if !IsTrafficGroupManagedNP(&ingress) || !IsTrafficGroupManagedNP(&egress) ||
				!reflect.DeepEqual(ingress.Spec.PodSelector, target) || !reflect.DeepEqual(ingress.Spec.Ingress, wantIngress) ||
				!reflect.DeepEqual(egress.Spec.PodSelector.MatchLabels, tt.source.selector) || !reflect.DeepEqual(egress.Spec.Egress, wantEgress) {
				t.Fatalf("monitoring permissions widened: ingress=%+v egress=%+v", ingress.Spec, egress.Spec)
			}
			wrongPort := service.DeepCopy()
			wrongPort.Spec.Ports[0].TargetPort = intstr.FromString("unrelated")
			wrongSelector := service.DeepCopy()
			wrongSelector.Spec.Selector["app"] = "unrelated"
			for _, invalid := range []*corev1.Service{nil, wrongPort, wrongSelector} {
				if len(find(tt.key.Namespace, "-ingress", invalid).Spec.Ingress) != 0 ||
					len(find(tt.source.namespace, "-egress", invalid).Spec.Egress) != 0 {
					t.Fatalf("invalid Service granted monitoring access: %+v", invalid)
				}
			}
		})
	}
}

func TestSystemServerBFLAllowsOnlySameTenantMeshEndpoints(t *testing.T) {
	const space, system = "user-space-alice", "user-system-alice"
	key := types.NamespacedName{Namespace: space, Name: "bfl"}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: space, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.23",
			Selector: map[string]string{"tier": "bfl"},
			Ports:    []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(8080)}},
		},
	}
	caller := map[string]string{"app": "systemserver", platformMeshControlPlaneLabel: "os-mesh"}
	target := map[string]string{"tier": "bfl", platformMeshControlPlaneLabel: "os-mesh", "traffic.olares.io/bfl-api-mtls": "required"}
	ports := []netv1.NetworkPolicyPort{tcpPort(4143)}
	services := map[types.NamespacedName]*corev1.Service{key: service}
	for _, namespace := range []string{space, system} {
		var found bool
		for _, policy := range BuildPlatformTrafficPolicies(namespace, services) {
			switch policy.Name {
			case "olares-platform-systemserver-bfl-apps-ingress":
				RestrictPlatformHTTPIngress(&policy)
				want := []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{platformPeer(system, caller)}, Ports: ports}}
				if !reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, target) || !reflect.DeepEqual(policy.Spec.Ingress, want) {
					t.Fatalf("unexpected BFL ingress: %+v", policy.Spec)
				}
				found = true
			case "olares-platform-systemserver-bfl-apps-egress":
				want := []netv1.NetworkPolicyEgressRule{{To: []netv1.NetworkPolicyPeer{platformPeer(space, target)}, Ports: ports}}
				if !reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, caller) || !reflect.DeepEqual(policy.Spec.Egress, want) {
					t.Fatalf("unexpected BFL egress: %+v", policy.Spec)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("no same-tenant BFL policy for %s", namespace)
		}
	}
	service.Spec.Ports[0].TargetPort = intstr.FromInt(8081)
	if got := SystemServerProviderEgressRules("alice", nil, service, nil); len(got) != 0 {
		t.Fatalf("changed BFL Service retained its egress grant: %+v", got)
	}
}

func TestSystemServerCitusEgressScopesCoordinatorTraffic(t *testing.T) {
	lookup := func(namespace, name string) *netv1.NetworkPolicy {
		for _, policy := range BuildPlatformTrafficPolicies(namespace, nil) {
			if policy.Name == name {
				return &policy
			}
		}
		return nil
	}
	out := lookup("user-system-alice", "olares-platform-systemserver-citus-egress")
	if !IsTrafficGroupManagedNP(out) {
		t.Fatal("the legacy sweep must retain the coordinator egress policy")
	}
	source := map[string]string{"app": "systemserver", "traffic.olares.io/platform-mesh": "true"}
	target := map[string]string{"app": "citus", "app.kubernetes.io/name": "citus", "statefulset.kubernetes.io/pod-name": "citus-0"}
	if !reflect.DeepEqual(out.Spec, netv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: source},
		PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
		Egress: []netv1.NetworkPolicyEgressRule{{
			To:    []netv1.NetworkPolicyPeer{platformPeer("os-platform", target)},
			Ports: []netv1.NetworkPolicyPort{tcpPort(5432)},
		}},
	}) {
		t.Fatalf("unexpected system-server egress: %+v", out.Spec)
	}
	for _, ns := range []string{"user-space-alice", "user-system-", "os-framework", "os-platform"} {
		if lookup(ns, out.Name) != nil {
			t.Fatalf("unexpected system-server rule in %s", ns)
		}
	}
	if lookup("os-platform", "olares-platform-systemserver-citus-ingress") != nil {
		t.Fatal("the existing Citus ingress policy must remain authoritative")
	}
}

func TestPlatformTrafficInventoryOnlyAddsVerifiedPorts(t *testing.T) {
	for _, flow := range platformServiceFlows {
		blocked := []int32{17171, 18001, 18002, 8222}
		if flow.name == integrationInfisicalFlowName {
			_, ports := flow.destination()
			if !reflect.DeepEqual(ports, []netv1.NetworkPolicyPort{tcpPort(4143)}) {
				t.Fatal("the Infisical reader Service must only emit a mesh transport grant")
			}
		} else {
			blocked = append(blocked, 8080)
		}
		if flow.name != "authelia-lldap-token" {
			blocked = append(blocked, 17170)
		}
		if slices.Contains(blocked, flow.servicePort) || slices.Contains(blocked, flow.targetPort) {
			t.Fatalf("%s grants an unapproved port", flow.name)
		}
	}
	for _, policy := range BuildPlatformTrafficPolicies("user-space-test", nil) {
		if len(policy.Spec.Ingress) != 0 || len(policy.Spec.Egress) != 0 {
			t.Fatalf("tenant received a grant without a matching Service: %+v", policy)
		}
	}
	ingress := NPAllowFromL4("os-gateway").Spec
	if !reflect.DeepEqual(ingress.PodSelector.MatchLabels, gatewayDataPlanePods("app-gateway")) ||
		!reflect.DeepEqual(ingress.Ingress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(8443), tcpPort(9444)}) {
		t.Fatalf("unexpected L4 listener scope: %+v", ingress)
	}
}

func TestAutheliaLLDAPTokenTrafficRequiresMatchingService(t *testing.T) {
	key := types.NamespacedName{Namespace: "os-platform", Name: "lldap-service"}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.233.7.245",
			Selector: map[string]string{"app": "lldap"},
			Ports: []corev1.ServicePort{
				{Port: 3890, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(3890)},
				{Port: 17170, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(17170)},
				{Port: 17171, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(17171)},
			},
		},
	}
	policy := func(namespace, name string, service *corev1.Service) netv1.NetworkPolicy {
		t.Helper()
		for _, p := range BuildPlatformTrafficPolicies(namespace, map[types.NamespacedName]*corev1.Service{key: service}) {
			if p.Name == "olares-platform-"+name {
				if !IsTrafficGroupManagedNP(&p) {
					t.Fatalf("legacy sweep would prune %s/%s", namespace, p.Name)
				}
				return p
			}
		}
		t.Fatalf("policy %s/%s is missing", namespace, name)
		return netv1.NetworkPolicy{}
	}
	source := map[string]string{"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true"}
	out := policy("os-framework", "authelia-lldap-token-egress", svc)
	in := policy(key.Namespace, "authelia-lldap-token-ingress", svc)
	wantPort := []netv1.NetworkPolicyPort{tcpPort(17170)}
	wantEgress := []netv1.NetworkPolicyEgressRule{
		{To: []netv1.NetworkPolicyPeer{platformPeer(key.Namespace, svc.Spec.Selector)}, Ports: wantPort},
		{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.233.7.245/32"}}}, Ports: wantPort},
	}
	wantIngress := []netv1.NetworkPolicyIngressRule{{
		From: []netv1.NetworkPolicyPeer{platformPeer("os-framework", source)}, Ports: wantPort,
	}}
	if !reflect.DeepEqual(out.Spec.PodSelector.MatchLabels, source) || !reflect.DeepEqual(out.Spec.Egress, wantEgress) ||
		!reflect.DeepEqual(in.Spec.PodSelector.MatchLabels, svc.Spec.Selector) || !reflect.DeepEqual(in.Spec.Ingress, wantIngress) {
		t.Fatalf("unexpected LLDAP token API grants: egress=%+v ingress=%+v", out.Spec, in.Spec)
	}
	svc.Spec.Ports = slices.Delete(svc.Spec.Ports, 1, 2)
	if len(policy("os-framework", "authelia-lldap-token-egress", svc).Spec.Egress) != 0 ||
		len(policy(key.Namespace, "authelia-lldap-token-ingress", svc).Spec.Ingress) != 0 ||
		len(policy("os-framework", "authelia-ldap-egress", svc).Spec.Egress) != 2 {
		t.Fatal("removing the token API port must revoke only the token API grants")
	}
}

func TestSystemServerHeadscaleManagementEgress(t *testing.T) {
	key := types.NamespacedName{Namespace: "os-network", Name: "headscale-server-svc"}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.23", Selector: map[string]string{"app": "headscale"},
			Ports: []corev1.ServicePort{
				{Port: 8000, TargetPort: intstr.FromString("management"), Protocol: corev1.ProtocolTCP},
				{Port: 8001, TargetPort: intstr.FromString("policy"), Protocol: corev1.ProtocolTCP},
				{Port: 8080, TargetPort: intstr.FromString("http"), Protocol: corev1.ProtocolTCP},
			},
		},
	}
	if !slices.Contains(SystemServerDependencyServices(), key) {
		t.Fatal("Headscale Service is missing from the route dependency inventory")
	}
	want := []netv1.NetworkPolicyEgressRule{
		{To: []netv1.NetworkPolicyPeer{platformPeer("os-network", map[string]string{"app": "headscale"})}, Ports: []netv1.NetworkPolicyPort{tcpPort(8000)}},
		{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.96.0.23/32"}}}, Ports: []netv1.NetworkPolicyPort{tcpPort(8000)}},
	}
	if got := SystemServerDependencyEgressRules(map[types.NamespacedName]*corev1.Service{key: service}); !reflect.DeepEqual(want, got) {
		t.Fatalf("unexpected Headscale management egress: %+v", got)
	}
	for _, bad := range []func(*corev1.Service){
		func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromString("policy") },
		func(s *corev1.Service) { s.Spec.Ports = s.Spec.Ports[1:] },
		func(s *corev1.Service) { s.Spec.Selector["app"] = "unrelated" },
	} {
		mutated := service.DeepCopy()
		bad(mutated)
		if got := SystemServerDependencyEgressRules(map[types.NamespacedName]*corev1.Service{key: mutated}); len(got) != 0 {
			t.Fatalf("unverified Service granted egress: %+v", got)
		}
	}
}

func TestSystemServerVaultEgressUsesOnlyMeshedRPC(t *testing.T) {
	key := types.NamespacedName{Namespace: "os-framework", Name: "vault-server"}
	vault := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.24",
			Selector: map[string]string{"app": "vault-server"},
			Ports: []corev1.ServicePort{
				{Name: "server", Port: 3000, TargetPort: intstr.FromInt32(3000), Protocol: corev1.ProtocolTCP},
				{Name: "admin", Port: 3010, TargetPort: intstr.FromInt32(3010), Protocol: corev1.ProtocolTCP},
			},
		},
	}
	if !slices.Contains(SystemServerDependencyServices(), key) {
		t.Fatal("Vault Service is missing from the route dependency inventory")
	}
	services := map[types.NamespacedName]*corev1.Service{key: vault}
	want := []netv1.NetworkPolicyEgressRule{{
		To: []netv1.NetworkPolicyPeer{platformPeer("os-framework", map[string]string{
			"app": "vault-server", "linkerd.io/control-plane-ns": "os-mesh",
		})},
		Ports: []netv1.NetworkPolicyPort{tcpPort(3000), tcpPort(4143)},
	}}
	if got := SystemServerDependencyEgressRules(services); !reflect.DeepEqual(got, want) {
		t.Fatalf("Vault egress must use meshed RPC endpoints only: %+v", got)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*corev1.Service)
	}{
		{"management-only", func(s *corev1.Service) { s.Spec.Ports = s.Spec.Ports[1:] }},
		{"redirected to management", func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt32(3010) }},
		{"unexpected selector", func(s *corev1.Service) { s.Spec.Selector["app"] = "other" }},
		{"foreign namespace", func(s *corev1.Service) { s.Namespace = "user-system-other" }},
		{"external alias", func(s *corev1.Service) { s.Spec.Type = corev1.ServiceTypeExternalName }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mutated := vault.DeepCopy()
			tc.mutate(mutated)
			if got := SystemServerDependencyEgressRules(map[types.NamespacedName]*corev1.Service{key: mutated}); len(got) != 0 {
				t.Fatalf("unverified Vault granted egress: %+v", got)
			}
		})
	}
}

func TestSystemServerDesktopDependenciesRequireVerifiedServices(t *testing.T) {
	lldapKey := types.NamespacedName{Namespace: "os-platform", Name: "lldap-service"}
	marketKey := types.NamespacedName{Namespace: "os-framework", Name: "appstore-svc"}
	searchKey := types.NamespacedName{Namespace: "os-framework", Name: "search3"}
	monitorKey := types.NamespacedName{Namespace: "os-framework", Name: "monitoring-server"}
	filesKey := types.NamespacedName{Namespace: "os-framework", Name: "files-service"}
	backupKey := types.NamespacedName{Namespace: "os-framework", Name: "backup-server"}
	for _, tc := range []struct {
		key         types.NamespacedName
		selector    map[string]string
		servicePort int32
		targetPort  int32
		wantRules   int
	}{
		{lldapKey, map[string]string{"app": "lldap"}, 17170, 17170, 2},
		{marketKey, map[string]string{"app": "appstore"}, 81, 8080, 1},
		{searchKey, map[string]string{"app": "search3"}, 80, 8080, 1},
		{monitorKey, map[string]string{"app": "monitoring-server"}, 80, 8000, 1},
		{filesKey, map[string]string{"app": "files"}, 80, 80, 1},
		{backupKey, map[string]string{"tier": "backup"}, 8082, 8082, 3},
	} {
		t.Run(tc.key.Name, func(t *testing.T) {
			service := &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Namespace: tc.key.Namespace, Name: tc.key.Name},
				Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.10",
					Selector: tc.selector, Ports: []corev1.ServicePort{{
						Port: tc.servicePort, TargetPort: intstr.FromInt32(tc.targetPort), Protocol: corev1.ProtocolTCP,
					}},
				},
			}
			if !slices.Contains(SystemServerDependencyServices(), tc.key) {
				t.Fatal("route reconciliation cannot discover the dependency Service")
			}
			services := map[types.NamespacedName]*corev1.Service{tc.key: service}
			got := SystemServerDependencyEgressRules(services)
			if len(got) != tc.wantRules {
				t.Fatalf("verified Service yielded %d rules, want %d", len(got), tc.wantRules)
			}
			if tc.key == searchKey || tc.key == filesKey || tc.key == marketKey || tc.key == monitorKey {
				peer := platformPeer("os-framework", map[string]string{
					"app": tc.selector["app"], platformMeshControlPlaneLabel: "os-mesh", "traffic.olares.io/platform-mesh": "true",
				})
				ports := []netv1.NetworkPolicyPort{tcpPort(4143)}
				if tc.key == searchKey {
					ports = append([]netv1.NetworkPolicyPort{tcpPort(tc.targetPort)}, ports...)
				}
				if !reflect.DeepEqual(got, []netv1.NetworkPolicyEgressRule{{
					To: []netv1.NetworkPolicyPeer{peer}, Ports: ports,
				}}) {
					t.Fatalf("%s egress must use enrolled endpoints only: %+v", tc.key.Name, got)
				}
				service.Spec.Selector = map[string]string{"app": "unrelated"}
				if got := SystemServerDependencyEgressRules(services); len(got) != 0 {
					t.Fatalf("mismatched %s selector retained egress: %+v", tc.key.Name, got)
				}
				service.Spec.Selector = tc.selector
			}
			if tc.key == backupKey {
				proxyRule := got[len(got)-1]
				peer := proxyRule.To[0]
				if len(proxyRule.To) != 1 || peer.IPBlock != nil ||
					peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "os-framework" ||
					peer.PodSelector.MatchLabels[platformMeshControlPlaneLabel] != "os-mesh" ||
					!reflect.DeepEqual(proxyRule.Ports, []netv1.NetworkPolicyPort{tcpPort(4143)}) {
					t.Fatalf("proxy access must be confined to enrolled endpoints: %+v", proxyRule)
				}
				for key, value := range tc.selector {
					if peer.PodSelector.MatchLabels[key] != value {
						t.Fatalf("proxy access is missing target selector %s=%s", key, value)
					}
				}
			}
			service.Spec.Ports[0].TargetPort = intstr.FromInt32(tc.targetPort + 1)
			if got := SystemServerDependencyEgressRules(services); len(got) != 0 {
				t.Fatalf("retargeted Service retained egress: %+v", got)
			}
			delete(services, tc.key)
			if got := SystemServerDependencyEgressRules(services); len(got) != 0 {
				t.Fatalf("absent Service retained egress: %+v", got)
			}
		})
	}
	tenant := "user-system-alice"
	active := []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Namespace: tenant, Labels: map[string]string{
		"app": "systemserver", "traffic.olares.io/platform-mesh": "true",
	}}}}
	if !slices.Contains(ActivePlatformTrafficServices(tenant, active), lldapKey) || slices.Contains(ActivePlatformTrafficServices(tenant, nil), lldapKey) {
		t.Fatal("LLDAP token verification is a readiness dependency of the active system-server")
	}
	for _, dep := range ActivePlatformTrafficServices(tenant, active) {
		if dep == monitorKey || dep == filesKey || dep == backupKey || dep == searchKey {
			t.Fatalf("optional provider %s must not block tenant namespace isolation", dep)
		}
	}
}

func TestBFLBackupEgressDoesNotGateBootstrap(t *testing.T) {
	namespace := "user-space-alice"
	active := []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Labels: map[string]string{
		"tier": "bfl", platformMeshControlPlaneLabel: "os-mesh",
	}}}}
	if !slices.Contains(PlatformTrafficServices(namespace), BackupBackendService) ||
		slices.Contains(ActivePlatformTrafficServices(namespace, active), BackupBackendService) {
		t.Fatal("Backup must reconcile without gating BFL bootstrap")
	}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: BackupBackendService.Namespace, Name: BackupBackendService.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.10",
			Selector: map[string]string{"tier": "backup"},
			Ports:    []corev1.ServicePort{{Port: 8082, TargetPort: intstr.FromInt32(8082), Protocol: corev1.ProtocolTCP}},
		},
	}
	for _, policy := range BuildPlatformTrafficPolicies(namespace, map[types.NamespacedName]*corev1.Service{BackupBackendService: service}) {
		if policy.Name != "olares-platform-bfl-backup-mesh-egress" {
			continue
		}
		if !reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, active[0].Labels) ||
			len(policy.Spec.Egress) != 2 ||
			!reflect.DeepEqual(policy.Spec.Egress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(8082), tcpPort(4143)}) ||
			!reflect.DeepEqual(policy.Spec.Egress[0].To, []netv1.NetworkPolicyPeer{platformPeer("os-framework", map[string]string{
				"tier": "backup", platformMeshControlPlaneLabel: "os-mesh",
			})}) {
			t.Fatalf("unexpected BFL Backup policy scope: %+v", policy.Spec)
		}
		return
	}
	t.Fatal("missing BFL Backup policy")
}

func TestL4HostIngressTracksOnlySelectedNodeAddresses(t *testing.T) {
	l4 := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "os-network", Labels: map[string]string{"app": "l4-bfl-proxy", "tier": "bfl"}},
		Spec:       corev1.PodSpec{HostNetwork: true, NodeName: "edge", ServiceAccountName: "os-network-internal"},
		Status:     corev1.PodStatus{HostIP: "192.168.1.2", HostIPs: []corev1.HostIP{{IP: "fd00::2"}}},
	}
	unowned := l4.DeepCopy()
	unowned.Spec.ServiceAccountName = "default"
	unowned.Status.HostIP = "192.168.1.3"
	deleting := l4.DeepCopy()
	now := metav1.Now()
	deleting.DeletionTimestamp = &now
	deleting.Status.HostIP = "192.168.1.4"
	policy := L4HostNetworkIngressPolicy([]corev1.Pod{l4, *unowned, *deleting})
	if !IsTrafficGroupManagedNP(&policy) || len(policy.Spec.Ingress) != 1 {
		t.Fatalf("missing managed L4 host ingress: %+v", policy)
	}
	want := []netv1.NetworkPolicyPeer{
		{IPBlock: &netv1.IPBlock{CIDR: "192.168.1.2/32"}},
		{IPBlock: &netv1.IPBlock{CIDR: "fd00::2/128"}},
	}
	if rule := policy.Spec.Ingress[0]; !reflect.DeepEqual(rule.From, want) ||
		!reflect.DeepEqual(rule.Ports, []netv1.NetworkPolicyPort{tcpPort(8443), tcpPort(9444)}) {
		t.Fatalf("unexpected L4 host scope: %+v", rule)
	}
	if got := L4HostNetworkIngressPolicy([]corev1.Pod{*deleting}); len(got.Spec.Ingress) != 0 {
		t.Fatalf("old host remained allowed: %+v", got.Spec)
	}
}

func TestLLDAPNATSPreservesOnlyTheNativeServicePort(t *testing.T) {
	key := types.NamespacedName{Namespace: "os-platform", Name: "nats"}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, Selector: natsPods,
			Ports: []corev1.ServicePort{
				{Name: "nats", Port: 4222, TargetPort: intstr.FromString("nats"), Protocol: corev1.ProtocolTCP},
				{Name: "http-monitor", Port: 8222, TargetPort: intstr.FromInt(8222), Protocol: corev1.ProtocolTCP},
			},
		},
	}
	var inbound, outbound bool
	for _, policy := range BuildPlatformTrafficPolicies("os-platform", map[types.NamespacedName]*corev1.Service{key: service}) {
		switch policy.Name {
		case "olares-platform-lldap-nats-ingress":
			inbound = len(policy.Spec.Ingress) == 1 &&
				reflect.DeepEqual(policy.Spec.Ingress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(4222)}) &&
				reflect.DeepEqual(policy.Spec.Ingress[0].From, []netv1.NetworkPolicyPeer{platformPeer("os-platform", map[string]string{"app": "lldap"})})
		case "olares-platform-lldap-nats-egress":
			outbound = len(policy.Spec.Egress) == 1 &&
				reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, map[string]string{"app": "lldap"}) &&
				reflect.DeepEqual(policy.Spec.Egress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(4222)})
		}
	}
	if !inbound || !outbound {
		t.Fatalf("missing scoped LLDAP NATS rules: ingress=%v egress=%v", inbound, outbound)
	}
}

func TestAutheliaFrontendTransportStaysWithinTenant(t *testing.T) {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "user-system-alice", Name: "authelia-backend"},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.12",
			Selector: map[string]string{"app": "systemserver"},
			Ports:    []corev1.ServicePort{{Port: 9091, TargetPort: intstr.FromInt(9091), Protocol: corev1.ProtocolTCP}},
		},
	}
	key := types.NamespacedName{Namespace: service.Namespace, Name: service.Name}
	services := map[types.NamespacedName]*corev1.Service{key: service}
	if got := PlatformTrafficNamespaces(key); !reflect.DeepEqual(got, []string{"user-space-alice", "user-system-alice"}) {
		t.Fatalf("Service change must enqueue both tenant namespaces: %v", got)
	}
	egress := BuildPlatformTrafficPolicies("user-space-alice", services)[0]
	ingress := BuildPlatformTrafficPolicies("user-system-alice", services)[0]
	if len(egress.Spec.Egress) != 2 || len(ingress.Spec.Ingress) != 1 || !IsTrafficGroupManagedNP(&egress) || !IsTrafficGroupManagedNP(&ingress) {
		t.Fatalf("expected two persistent transport policies: %+v %+v", egress, ingress)
	}
	backend := map[string]string{"app": "systemserver", platformMeshControlPlaneLabel: "os-mesh"}
	frontend := map[string]string{"app": "authelia", platformMeshControlPlaneLabel: "os-mesh"}
	ports := []netv1.NetworkPolicyPort{tcpPort(9091), tcpPort(4143)}
	if !reflect.DeepEqual(ingress.Spec.PodSelector.MatchLabels, backend) ||
		!reflect.DeepEqual(egress.Spec.PodSelector.MatchLabels, frontend) ||
		!reflect.DeepEqual(ingress.Spec.Ingress[0].From, []netv1.NetworkPolicyPeer{platformPeer("user-space-alice", frontend)}) ||
		!reflect.DeepEqual(egress.Spec.Egress[0].To, []netv1.NetworkPolicyPeer{platformPeer("user-system-alice", backend)}) ||
		!reflect.DeepEqual(ingress.Spec.Ingress[0].Ports, ports) ||
		!reflect.DeepEqual(egress.Spec.Egress[0].Ports, ports) ||
		!reflect.DeepEqual(egress.Spec.Egress[1].Ports, []netv1.NetworkPolicyPort{tcpPort(9091)}) {
		t.Fatalf("transport selected an unexpected workload or port: %+v %+v", egress.Spec, ingress.Spec)
	}
	if got := BuildPlatformTrafficPolicies("user-space-bob", services)[0]; len(got.Spec.Egress) != 0 {
		t.Fatalf("another tenant's Service activated egress: %+v", got.Spec)
	}
	service.Spec.Ports[0].TargetPort = intstr.FromInt(8080)
	if got := BuildPlatformTrafficPolicies("user-system-alice", services)[0]; len(got.Spec.Ingress) != 0 {
		t.Fatalf("retargeting the Service must withdraw ingress: %+v", got.Spec)
	}
}

func TestSystemFrontendGrantsUseOnlyVerifiedServicePorts(t *testing.T) {
	space := "user-space-alice"
	bflKey := types.NamespacedName{Namespace: space, Name: "bfl"}
	natsKey := NATSBackendService
	redisKey := KvrocksBackendService
	services := map[types.NamespacedName]*corev1.Service{
		bflKey: {
			ObjectMeta: metav1.ObjectMeta{Namespace: space, Name: bflKey.Name},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP,
				Selector: map[string]string{"tier": "bfl"}, ClusterIP: "10.96.0.13",
				Ports: []corev1.ServicePort{
					{Port: 80, TargetPort: intstr.FromInt(8080), Protocol: corev1.ProtocolTCP},
					{Port: 443, TargetPort: intstr.FromInt(443), Protocol: corev1.ProtocolTCP},
				}},
		},
		CitusBackendService: {
			ObjectMeta: metav1.ObjectMeta{Namespace: CitusBackendService.Namespace, Name: CitusBackendService.Name},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: corev1.ClusterIPNone, Selector: citusPods,
				Ports: []corev1.ServicePort{{Port: 5432, TargetPort: intstr.FromInt(5432), Protocol: corev1.ProtocolTCP}}},
		},
		natsKey: {
			ObjectMeta: metav1.ObjectMeta{Namespace: natsKey.Namespace, Name: natsKey.Name},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP,
				Selector: natsPods,
				Ports:    []corev1.ServicePort{{Port: 4222, TargetPort: intstr.FromInt(4222), Protocol: corev1.ProtocolTCP}}},
		},
		redisKey: {
			ObjectMeta: metav1.ObjectMeta{Namespace: redisKey.Namespace, Name: redisKey.Name},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP,
				Selector: kvrocksPods, ClusterIP: "10.96.0.20",
				Ports: []corev1.ServicePort{{Port: 6379, TargetPort: intstr.FromInt(6666), Protocol: corev1.ProtocolTCP}}},
		},
	}
	policies := map[string]netv1.NetworkPolicy{}
	for _, p := range BuildPlatformTrafficPolicies(space, services) {
		policies[p.Name] = p
	}
	for _, tc := range []struct {
		name, app, namespace string
		servicePort          int32
		target               []netv1.NetworkPolicyPort
	}{
		{"login-bfl", "authelia", space, 80, []netv1.NetworkPolicyPort{tcpPort(8080), tcpPort(4143)}},
		{"desktop-bfl", "olares-app", space, 80, []netv1.NetworkPolicyPort{tcpPort(8080), tcpPort(4143)}},
		{"desktop-citus", "olares-app", CitusBackendService.Namespace, 0, []netv1.NetworkPolicyPort{tcpPort(5432)}},
		{"desktop-nats", "olares-app", natsKey.Namespace, 0, []netv1.NetworkPolicyPort{tcpPort(4222)}},
		{"desktop-redis", "olares-app", redisKey.Namespace, 6379, []netv1.NetworkPolicyPort{tcpPort(6666)}},
	} {
		p := policies["olares-platform-"+tc.name+"-egress"]
		if p.Spec.PodSelector.MatchLabels["app"] != tc.app || len(p.Spec.Egress) == 0 ||
			p.Spec.Egress[0].To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != tc.namespace ||
			!reflect.DeepEqual(p.Spec.Egress[0].Ports, tc.target) {
			t.Fatalf("unexpected transport for %s: %+v", tc.name, p.Spec)
		}
		if tc.name == "desktop-citus" && (len(p.Spec.Egress) != 1 || p.Spec.Egress[0].To[0].PodSelector.MatchLabels["statefulset.kubernetes.io/pod-name"] != "citus-0") {
			t.Fatal("frontend PostgreSQL traffic must be restricted to the coordinator")
		}
		if tc.servicePort != 0 &&
			(len(p.Spec.Egress) != 2 || !reflect.DeepEqual(p.Spec.Egress[1].Ports, []netv1.NetworkPolicyPort{tcpPort(tc.servicePort)})) {
			t.Fatalf("unexpected virtual Service ports for %s: %+v", tc.name, p.Spec)
		}
	}
}

func TestDesktopBFLCompatibilityOnlyAllowsSameTenantUnmeshedAPI(t *testing.T) {
	space := "user-space-alice"
	key := types.NamespacedName{Namespace: space, Name: "bfl"}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.13", Selector: map[string]string{"tier": "bfl"},
			Ports: []corev1.ServicePort{
				{Port: 80, TargetPort: intstr.FromInt(8080), Protocol: corev1.ProtocolTCP},
				{Port: 443, TargetPort: intstr.FromInt(443), Protocol: corev1.ProtocolTCP},
			},
		},
	}
	services := map[types.NamespacedName]*corev1.Service{key: svc}
	lookup := func(namespace string) (out, in *netv1.NetworkPolicy) {
		for _, policy := range BuildPlatformTrafficPolicies(namespace, services) {
			switch policy.Name {
			case "olares-platform-desktop-bfl-unmeshed-egress":
				out = &policy
			case "olares-platform-desktop-bfl-unmeshed-ingress":
				in = &policy
			}
		}
		return out, in
	}
	out, in := lookup(space)
	if !IsTrafficGroupManagedNP(out) || !IsTrafficGroupManagedNP(in) ||
		len(out.Spec.Egress) != 1 || len(in.Spec.Ingress) != 1 {
		t.Fatalf("expected a managed egress and ingress rule: %+v %+v", out, in)
	}
	desktop := map[string]string{"app": "olares-app", "linkerd.io/control-plane-ns": "os-mesh"}
	if !reflect.DeepEqual(out.Spec.PodSelector.MatchLabels, desktop) ||
		!reflect.DeepEqual(in.Spec.Ingress[0].From, []netv1.NetworkPolicyPeer{platformPeer(space, desktop)}) ||
		!reflect.DeepEqual(in.Spec.Ingress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(8080)}) {
		t.Fatalf("unexpected Desktop source or BFL ingress port: %+v %+v", out.Spec, in.Spec)
	}
	to := out.Spec.Egress[0].To
	if len(to) != 1 || to[0].IPBlock != nil ||
		!reflect.DeepEqual(to[0].NamespaceSelector, platformPeer(space, nil).NamespaceSelector) ||
		!reflect.DeepEqual(to[0].PodSelector, &in.Spec.PodSelector) ||
		!reflect.DeepEqual(out.Spec.Egress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(8080)}) {
		t.Fatalf("unexpected BFL egress destination: %+v", out.Spec)
	}
	target, err := metav1.LabelSelectorAsSelector(&in.Spec.PodSelector)
	if err != nil || !target.Matches(labels.Set{"tier": "bfl"}) ||
		target.Matches(labels.Set{"tier": "other"}) ||
		target.Matches(labels.Set{"tier": "bfl", "linkerd.io/control-plane-ns": "os-mesh"}) ||
		target.Matches(labels.Set{"tier": "bfl", "linkerd.io/control-plane-ns": "another-mesh"}) {
		t.Fatalf("the compatibility policy must select only unmeshed BFL Pods: %v %v", target, err)
	}
	if otherOut, otherIn := lookup("user-space-bob"); len(otherOut.Spec.Egress) != 0 || len(otherIn.Spec.Ingress) != 0 {
		t.Fatal("a tenant received compatibility grants from another tenant's Service")
	}
	svc.Spec.Ports[0].TargetPort = intstr.FromInt(443)
	out, in = lookup(space)
	if len(out.Spec.Egress) != 0 || len(in.Spec.Ingress) != 0 {
		t.Fatal("retargeting the BFL API must withdraw both grants")
	}
	delete(services, key)
	out, in = lookup(space)
	if len(out.Spec.Egress) != 0 || len(in.Spec.Ingress) != 0 {
		t.Fatal("deleting the Service must withdraw both grants")
	}
}

func TestBFLMeshTransportForRegisteredCallers(t *testing.T) {
	key := types.NamespacedName{Namespace: "user-space-alice", Name: "bfl"}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.13",
			Selector: map[string]string{"tier": "bfl"},
			Ports:    []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt(8080), Protocol: corev1.ProtocolTCP}},
		},
	}
	services := map[types.NamespacedName]*corev1.Service{key: svc}
	lookup := func(namespace, name string) netv1.NetworkPolicy {
		t.Helper()
		for _, policy := range BuildPlatformTrafficPolicies(namespace, services) {
			if policy.Name == "olares-platform-"+name {
				if !IsTrafficGroupManagedNP(&policy) {
					t.Fatalf("legacy sweep would prune %s", policy.Name)
				}
				return policy
			}
		}
		t.Fatalf("missing policy %s/%s", namespace, name)
		return netv1.NetworkPolicy{}
	}
	ports := []netv1.NetworkPolicyPort{tcpPort(8080), tcpPort(4143)}
	backend := map[string]string{"tier": "bfl", "linkerd.io/control-plane-ns": "os-mesh"}
	for _, tc := range []struct {
		name, namespace string
		selector        map[string]string
	}{
		{"authelia-bfl-mesh", "os-framework", map[string]string{
			"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh",
		}},
		{"bfl-cert-refresh", key.Namespace, map[string]string{
			"app.kubernetes.io/name": "bfl-cert-refresh", "linkerd.io/control-plane-ns": "os-mesh",
		}},
		{"desktop-bfl", key.Namespace, map[string]string{
			"app": "olares-app", "linkerd.io/control-plane-ns": "os-mesh",
		}},
		{"login-bfl", key.Namespace, map[string]string{
			"app": "authelia", "linkerd.io/control-plane-ns": "os-mesh",
		}},
		{"wizard-bfl", key.Namespace, map[string]string{
			"app": "wizard", "linkerd.io/control-plane-ns": "os-mesh",
		}},
		{"tapr-images-bfl", "user-system-alice", map[string]string{
			"app": "tapr-images", "linkerd.io/control-plane-ns": "os-mesh",
		}},
		{"vault-bfl", "os-framework", map[string]string{
			"app": "vault-server", "linkerd.io/control-plane-ns": "os-mesh",
		}},
	} {
		out, in := lookup(tc.namespace, tc.name+"-egress"), lookup(key.Namespace, tc.name+"-ingress")
		if len(out.Spec.Egress) != 2 || len(in.Spec.Ingress) != 1 ||
			!reflect.DeepEqual(out.Spec.PodSelector.MatchLabels, tc.selector) ||
			!reflect.DeepEqual(in.Spec.PodSelector.MatchLabels, backend) ||
			!reflect.DeepEqual(out.Spec.Egress[0].To, []netv1.NetworkPolicyPeer{platformPeer(key.Namespace, backend)}) ||
			!reflect.DeepEqual(in.Spec.Ingress[0].From, []netv1.NetworkPolicyPeer{platformPeer(tc.namespace, tc.selector)}) ||
			!reflect.DeepEqual(out.Spec.Egress[0].Ports, ports) || !reflect.DeepEqual(in.Spec.Ingress[0].Ports, ports) {
			t.Fatalf("unexpected mTLS transport for %s: %+v %+v", tc.name, out.Spec, in.Spec)
		}
	}
	delete(services, key)
	if len(lookup("os-framework", "authelia-bfl-mesh-egress").Spec.Egress) != 0 ||
		len(lookup("os-framework", "vault-bfl-egress").Spec.Egress) != 0 ||
		len(lookup(key.Namespace, "bfl-cert-refresh-egress").Spec.Egress) != 0 ||
		len(lookup(key.Namespace, "authelia-bfl-mesh-ingress").Spec.Ingress) != 0 ||
		len(lookup(key.Namespace, "bfl-cert-refresh-ingress").Spec.Ingress) != 0 {
		t.Fatal("deleting the tenant BFL Service must withdraw mesh data-plane grants")
	}
}

func TestVaultTrafficUsesItsOwnMeshedTenantProxy(t *testing.T) {
	for _, client := range []struct{ name, app string }{{"wizard", "wizard"}, {"desktop", "olares-app"}} {
		egress := "olares-platform-" + client.name + "-vault-egress"
		ingress := "olares-platform-" + client.name + "-vault-ingress"
		caller := map[string]string{"app": client.app, platformMeshControlPlaneLabel: "os-mesh"}
		proxy := map[string]string{"app": "systemserver", platformMeshControlPlaneLabel: "os-mesh"}
		for i, tenant := range []string{"alice", "bob"} {
			t.Run(client.name+"/"+tenant, func(t *testing.T) {
				space, system := "user-space-"+tenant, "user-system-"+tenant
				key := types.NamespacedName{Namespace: system, Name: "vault-server"}
				service := &corev1.Service{
					ObjectMeta: metav1.ObjectMeta{Namespace: system, Name: key.Name},
					Spec: corev1.ServiceSpec{
						Type: corev1.ServiceTypeClusterIP, ClusterIP: []string{"10.96.0.33", "10.96.0.34"}[i],
						Selector: map[string]string{"app": "systemserver"},
						Ports:    []corev1.ServicePort{{Port: 3000, TargetPort: intstr.FromInt(3000), Protocol: corev1.ProtocolTCP}},
					},
				}
				find := func(namespace, name string, svc *corev1.Service) netv1.NetworkPolicySpec {
					t.Helper()
					for _, policy := range BuildPlatformTrafficPolicies(namespace, map[types.NamespacedName]*corev1.Service{key: svc}) {
						if policy.Name == name && IsTrafficGroupManagedNP(&policy) {
							return policy.Spec
						}
					}
					t.Fatalf("missing managed policy %s/%s", namespace, name)
					return netv1.NetworkPolicySpec{}
				}
				out := find(space, egress, service)
				in := find(system, ingress, service)
				ports := []netv1.NetworkPolicyPort{tcpPort(3000), tcpPort(4143)}
				wantOut := []netv1.NetworkPolicyEgressRule{
					{To: []netv1.NetworkPolicyPeer{platformPeer(system, proxy)}, Ports: ports},
					{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: service.Spec.ClusterIP + "/32"}}}, Ports: []netv1.NetworkPolicyPort{tcpPort(3000)}},
				}
				wantIn := []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{platformPeer(space, caller)}, Ports: ports}}
				if !reflect.DeepEqual(out.PodSelector.MatchLabels, caller) || !reflect.DeepEqual(out.Egress, wantOut) ||
					!reflect.DeepEqual(in.PodSelector.MatchLabels, proxy) || !reflect.DeepEqual(in.Ingress, wantIn) {
					t.Fatalf("Vault RPC is not confined to its own meshed tenant proxy: egress=%+v ingress=%+v", out, in)
				}
				if !reflect.DeepEqual(PlatformTrafficNamespaces(key), []string{space, system}) {
					t.Fatal("a Vault Service update must reconcile both tenant namespaces")
				}
				pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: space, Labels: caller}}
				if !slices.Contains(ActivePlatformTrafficServices(space, []corev1.Pod{pod}), key) {
					t.Fatal("Vault RPC caller does not wait for the tenant Vault Service before egress isolation")
				}
				foreign := service.DeepCopy()
				foreign.Namespace = "user-system-foreign"
				wrongPort := service.DeepCopy()
				wrongPort.Spec.Ports[0].TargetPort = intstr.FromInt(3010)
				misdirected := service.DeepCopy()
				misdirected.Spec.Selector = map[string]string{"app": "vault-server"}
				for _, invalid := range []*corev1.Service{nil, foreign, wrongPort, misdirected} {
					if len(find(space, egress, invalid).Egress) != 0 || len(find(system, ingress, invalid).Ingress) != 0 {
						t.Fatal("missing or invalid tenant Vault Service grants traffic")
					}
				}
			})
		}
	}
}

func TestPasswordResetTransportDoesNotDependOnAppService(t *testing.T) {
	for _, tenant := range []string{"alice", "bob"} {
		t.Run(tenant, func(t *testing.T) {
			space, system := "user-space-"+tenant, "user-system-"+tenant
			key := types.NamespacedName{Namespace: system, Name: "authelia-backend-provider"}
			service := &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Namespace: system, Name: key.Name},
				Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.54",
					Selector: map[string]string{"app": "systemserver"},
					Ports:    []corev1.ServicePort{{Protocol: corev1.ProtocolTCP, Port: 28080, TargetPort: intstr.FromInt(28080)}},
				},
			}
			bfl := map[string]string{"tier": "bfl", platformMeshControlPlaneLabel: "os-mesh"}
			proxy := map[string]string{"app": "systemserver", platformMeshControlPlaneLabel: "os-mesh"}
			find := func(namespace, suffix string, svc *corev1.Service) netv1.NetworkPolicySpec {
				t.Helper()
				for _, policy := range BuildPlatformTrafficPolicies(namespace, map[types.NamespacedName]*corev1.Service{key: svc}) {
					if policy.Name == "olares-platform-bfl-auth-reset-"+suffix && IsTrafficGroupManagedNP(&policy) {
						return policy.Spec
					}
				}
				t.Fatalf("missing password reset policy in %s", namespace)
				return netv1.NetworkPolicySpec{}
			}
			out, in := find(space, "egress", service), find(system, "ingress", service)
			ports := []netv1.NetworkPolicyPort{tcpPort(28080), tcpPort(4143)}
			wantOut := []netv1.NetworkPolicyEgressRule{
				{To: []netv1.NetworkPolicyPeer{platformPeer(system, proxy)}, Ports: ports},
				{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.96.0.54/32"}}}, Ports: []netv1.NetworkPolicyPort{tcpPort(28080)}},
			}
			wantIn := []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{platformPeer(space, bfl)}, Ports: ports}}
			if !reflect.DeepEqual(out.PodSelector.MatchLabels, bfl) || !reflect.DeepEqual(out.Egress, wantOut) ||
				!reflect.DeepEqual(in.PodSelector.MatchLabels, proxy) || !reflect.DeepEqual(in.Ingress, wantIn) {
				t.Fatalf("reset path escapes the local tenant identity: egress=%+v ingress=%+v", out, in)
			}
			if !reflect.DeepEqual(PlatformTrafficNamespaces(key), []string{space, system}) {
				t.Fatal("password provider changes must reconcile both namespaces")
			}
			wrong := service.DeepCopy()
			wrong.Spec.Ports[0].TargetPort = intstr.FromInt(9091)
			foreign := service.DeepCopy()
			foreign.Namespace = "user-system-foreign"
			for _, invalid := range []*corev1.Service{nil, wrong, foreign} {
				if len(find(space, "egress", invalid).Egress) != 0 || len(find(system, "ingress", invalid).Ingress) != 0 {
					t.Fatal("missing, wrong-port or foreign password provider granted access")
				}
			}
		})
	}
}

func TestNotificationsDirectoryBootstrapIsScoped(t *testing.T) {
	destination := map[string]string{"app": "ks-apiserver", "tier": "backend"}
	key := types.NamespacedName{Namespace: "kubesphere-system", Name: "ks-apiserver"}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type:      corev1.ServiceTypeClusterIP,
			ClusterIP: "10.96.0.24",
			Selector:  destination,
			Ports: []corev1.ServicePort{{
				Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(9090),
			}},
		},
	}
	services := map[types.NamespacedName]*corev1.Service{key: service}
	find := func(namespace, direction string) netv1.NetworkPolicy {
		t.Helper()
		for _, policy := range BuildPlatformTrafficPolicies(namespace, services) {
			if policy.Name == "olares-platform-notifications-directory-"+direction {
				return policy
			}
		}
		t.Fatalf("missing notifications directory %s policy in %s", direction, namespace)
		return netv1.NetworkPolicy{}
	}
	caller := map[string]string{"app": "notifications-server"}
	ingress := find(key.Namespace, "ingress")
	RestrictPlatformHTTPIngress(&ingress)
	if !reflect.DeepEqual(ingress.Spec.PodSelector.MatchLabels, destination) ||
		!reflect.DeepEqual(ingress.Spec.Ingress, []netv1.NetworkPolicyIngressRule{{
			From:  []netv1.NetworkPolicyPeer{platformPeer("os-framework", caller)},
			Ports: []netv1.NetworkPolicyPort{tcpPort(9090)},
		}}) {
		t.Fatalf("unexpected directory bootstrap ingress: %+v", ingress.Spec)
	}
	egress := find("os-framework", "egress")
	if !reflect.DeepEqual(egress.Spec.PodSelector.MatchLabels, caller) ||
		!reflect.DeepEqual(egress.Spec.Egress, []netv1.NetworkPolicyEgressRule{
			{To: []netv1.NetworkPolicyPeer{platformPeer(key.Namespace, destination)}, Ports: []netv1.NetworkPolicyPort{tcpPort(9090)}},
			{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.96.0.24/32"}}}, Ports: []netv1.NetworkPolicyPort{tcpPort(80)}},
		}) {
		t.Fatalf("unexpected directory bootstrap egress: %+v", egress.Spec)
	}
	service.Spec.Ports[0].TargetPort = intstr.FromInt(9091)
	ingress = find(key.Namespace, "ingress")
	RestrictPlatformHTTPIngress(&ingress)
	if len(ingress.Spec.Ingress) != 0 || len(find("os-framework", "egress").Spec.Egress) != 0 {
		t.Fatal("directory bootstrap allowed an unexpected service target port")
	}
}

func TestRestrictPlatformHTTPIngress(t *testing.T) {
	flow := autheliaBFLMeshFlow("user-space-alice")
	dst, ports := flow.destination()
	policy := netv1.NetworkPolicy{ObjectMeta: npMeta("olares-platform-authelia-bfl-mesh-ingress", flow.service.Namespace), Spec: netv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: dst}, Ingress: []netv1.NetworkPolicyIngressRule{{Ports: ports, From: []netv1.NetworkPolicyPeer{platformPeer(flow.from.namespace, flow.from.selector), {NamespaceSelector: &metav1.LabelSelector{}}}}}}}
	RestrictPlatformHTTPIngress(&policy)
	if len(policy.Spec.Ingress) != 1 || len(policy.Spec.Ingress[0].From) != 1 || !reflect.DeepEqual(policy.Spec.Ingress[0].Ports, []netv1.NetworkPolicyPort{tcpPort(4143)}) {
		t.Fatalf("unexpected mesh grant: %v", policy.Spec)
	}
	delete(policy.Spec.PodSelector.MatchLabels, platformMeshControlPlaneLabel)
	RestrictPlatformHTTPIngress(&policy)
	if len(policy.Spec.Ingress) != 0 {
		t.Fatal("unenrolled target received HTTP ingress")
	}
}

func TestNativeDesktopEgressResolvesOnlyMeshReceivers(t *testing.T) {
	const ns = "user-space-alice"
	alias := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: DirectTenantAuthService(ns).Name, Namespace: ns}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "authelia-backend.os-framework.svc.cluster.local"}}
	pods := []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "olares-app", platformMeshControlPlaneLabel: "os-mesh"}}}}
	services := ActiveTenantTrafficServices(ns, pods, alias)
	for _, name := range []string{"app-service", "authelia-backend", "vault-server"} {
		if !slices.Contains(services, types.NamespacedName{Namespace: "os-framework", Name: name}) {
			t.Fatalf("missing %s: %v", name, services)
		}
	}
	for _, s := range services {
		if s.Namespace == "user-system-alice" {
			t.Fatalf("desktop still awaits retired proxy: %v", s)
		}
	}
	for _, f := range directPlatformFlows(ns) {
		if f.name != "direct-desktop-auth" {
			continue
		}
		dst, ports := f.destination()
		if dst[platformMeshControlPlaneLabel] != "os-mesh" || len(ports) != 1 || ports[0].Port.IntVal != 4143 {
			t.Fatal(dst, ports)
		}
	}
	alias.Spec.ExternalName = "authelia-backend.os-framework.example"
	if UsesDirectTenantAuth(alias) {
		t.Fatal("unrecognized receiver accepted")
	}
}
