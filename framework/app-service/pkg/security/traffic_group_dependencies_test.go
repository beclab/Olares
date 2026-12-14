package security

import (
	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

func TestCoreDNSEgressRuleLimitsServiceVIPs(t *testing.T) {
	valid := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "coredns", Namespace: "kube-system"},
		Spec: corev1.ServiceSpec{
			Type:       corev1.ServiceTypeClusterIP,
			ClusterIPs: []string{"10.233.0.3", "fd00::53", "invalid"},
			Selector:   map[string]string{"k8s-app": "kube-dns"},
			Ports: []corev1.ServicePort{
				{Port: 53, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt32(53)},
				{Port: 53, Protocol: corev1.ProtocolUDP, TargetPort: intstr.FromInt32(53)},
				{Port: 9153, Protocol: corev1.ProtocolTCP},
			},
		},
	}
	for _, tc := range []struct {
		name   string
		change func(*corev1.Service)
		vips   []string
	}{
		{name: "valid dual stack", vips: []string{"10.233.0.3/32", "fd00::53/128"}},
		{name: "different namespace", change: func(s *corev1.Service) { s.Namespace = "user-space-alice" }},
		{name: "different selector", change: func(s *corev1.Service) { s.Spec.Selector["k8s-app"] = "other" }},
		{name: "metrics as TCP target", change: func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt32(9153) }},
		{name: "named target without a verified port", change: func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromString("dns-tcp") }},
		{name: "no UDP", change: func(s *corev1.Service) { s.Spec.Ports = s.Spec.Ports[:1] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := valid.DeepCopy()
			if tc.change != nil {
				tc.change(service)
			}
			wantPeer := netv1.NetworkPolicyPeer{
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
				PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
			}
			want := netv1.NetworkPolicyEgressRule{
				To:    []netv1.NetworkPolicyPeer{wantPeer},
				Ports: []netv1.NetworkPolicyPort{tcpPort(53), udpPort(53)},
			}
			for _, cidr := range tc.vips {
				want.To = append(want.To, netv1.NetworkPolicyPeer{IPBlock: &netv1.IPBlock{CIDR: cidr}})
			}
			if rule := CoreDNSEgressRule(service); !reflect.DeepEqual(rule, want) {
				t.Fatalf("unexpected CoreDNS egress: %+v", rule)
			}
		})
	}
}

func TestTrafficGroupDependencyPolicies(t *testing.T) {
	meta := metav1.ObjectMeta{Namespace: "default", Name: "kubernetes"}
	service := &corev1.Service{
		ObjectMeta: meta,
		Spec: corev1.ServiceSpec{
			Type:       corev1.ServiceTypeClusterIP,
			ClusterIPs: []string{"10.233.0.1", "fd00::1", "invalid"},
			Ports: []corev1.ServicePort{
				{Name: "https", Protocol: corev1.ProtocolTCP, Port: 443},
				{Name: "other", Protocol: corev1.ProtocolTCP, Port: 8080},
			},
		},
	}
	endpoints := &corev1.Endpoints{
		ObjectMeta: meta,
		Subsets: []corev1.EndpointSubset{{
			Addresses:         []corev1.EndpointAddress{{IP: "192.168.128.102"}, {IP: "192.168.128.102"}, {IP: "0.0.0.0"}},
			NotReadyAddresses: []corev1.EndpointAddress{{IP: "192.168.128.103"}},
			Ports:             []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 6443}},
		}},
	}
	dns := BuildTrafficGroupDependencyPolicies("kube-system", service, endpoints)
	auth := BuildTrafficGroupDependencyPolicies("os-framework", service, endpoints)
	platform := BuildTrafficGroupDependencyPolicies("os-platform", service, endpoints)
	protected := BuildTrafficGroupDependencyPolicies("os-protected", service, endpoints)
	if len(dns) != 4 || len(auth) != 12 || len(protected) != 2 || len(BuildTrafficGroupDependencyPolicies("wordpress-test", service, endpoints)) != 0 {
		t.Fatal("unexpected dependency policy scope")
	}
	dnsSelector := map[string]string{"k8s-app": "kube-dns"}
	if spec := dns[0].Spec; !reflect.DeepEqual(spec.PodSelector.MatchLabels, dnsSelector) ||
		!reflect.DeepEqual(spec.PolicyTypes, []netv1.PolicyType{netv1.PolicyTypeIngress}) ||
		len(spec.Ingress) != 1 || len(spec.Ingress[0].From) != 1 ||
		!reflect.DeepEqual(spec.Ingress[0].From[0], netv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{{Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpExists}},
		}}) ||
		!reflect.DeepEqual(spec.Ingress[0].Ports, []netv1.NetworkPolicyPort{
			{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt(53))},
			{Protocol: ptr.To(corev1.ProtocolUDP), Port: ptr.To(intstr.FromInt(53))},
		}) {
		t.Fatalf("unexpected CoreDNS ingress: %+v", spec)
	}
	want := map[string]int32{"10.233.0.1/32": 443, "192.168.128.102/32": 6443, "fd00::1/128": 443}
	for _, item := range []struct {
		policy   netv1.NetworkPolicy
		selector map[string]string
	}{
		{dns[1], dnsSelector},
		{auth[0], map[string]string{"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true"}},
		{auth[2], map[string]string{"tier": "app-admission"}},
		{platform[0], map[string]string{"app": "lldap"}},
		{platform[2], map[string]string{"app": "tapr-middleware"}},
		{auth[4], map[string]string{"app": "tapr-sysevent"}},
		{auth[5], map[string]string{"app": "files", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh"}},
		{auth[6], map[string]string{"app": "search3", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh"}},
		{auth[7], map[string]string{"app": "search3monitor", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh"}},
		{protected[0], map[string]string{"app": "infisical"}},
		{protected[1], map[string]string{"app": "integration", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh"}},
	} {
		spec := item.policy.Spec
		got := make(map[string]int32)
		for _, rule := range spec.Egress {
			if len(rule.To) != 1 || rule.To[0].IPBlock == nil || len(rule.Ports) != 1 ||
				rule.Ports[0].Port == nil || rule.Ports[0].Protocol == nil || *rule.Ports[0].Protocol != corev1.ProtocolTCP {
				t.Fatalf("egress is not scoped to one address and TCP port: %+v", rule)
			}
			got[rule.To[0].IPBlock.CIDR] = int32(rule.Ports[0].Port.IntValue())
		}
		if !reflect.DeepEqual(spec.PodSelector.MatchLabels, item.selector) ||
			!reflect.DeepEqual(spec.PolicyTypes, []netv1.PolicyType{netv1.PolicyTypeEgress}) ||
			len(spec.Egress) != len(want) || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: unexpected API destinations: %v", item.policy.Namespace, got)
		}
	}

	for _, policy := range auth {
		if policy.Name != "olares-platform-webhook-app-admission" {
			continue
		}
		rules := policy.Spec.Ingress
		if len(rules) != 1 || !reflect.DeepEqual(rules[0].Ports, []netv1.NetworkPolicyPort{tcpPort(8433)}) ||
			!reflect.DeepEqual(rules[0].From, []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "192.168.128.102/32"}}}) {
			t.Fatalf("webhook must use real API sources and the Pod target port: %+v", rules)
		}
	}

	// Do not trust endpoint data from an unrelated namespace, or retain stale
	// endpoint destinations while the canonical Endpoints object is absent.
	endpoints.Namespace = "user-space-test"
	service.Spec.ClusterIP = "10.233.0.1"
	service.Spec.ClusterIPs = nil
	wantEgress := []netv1.NetworkPolicyEgressRule{{
		To:    []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.233.0.1/32"}}},
		Ports: []netv1.NetworkPolicyPort{{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt(443))}},
	}}
	for _, source := range []*corev1.Endpoints{endpoints, nil} {
		if got := BuildTrafficGroupDependencyPolicies("os-framework", service, source)[0].Spec.Egress; !reflect.DeepEqual(got, wantEgress) {
			t.Fatalf("unexpected destinations without canonical endpoints: %+v", got)
		}
	}

	// Endpoints without a valid canonical Service grant nothing.
	service.Spec.Selector = map[string]string{"app": "unrelated"}
	if got := BuildTrafficGroupDependencyPolicies("os-framework", service, endpoints)[0].Spec.Egress; len(got) != 0 {
		t.Fatalf("unexpected egress for invalid API Service: %+v", got)
	}
}

func TestTrafficGroupPolicyOwnership(t *testing.T) {
	if IsTrafficGroupManagedNP(nil) {
		t.Fatal("nil policy claimed")
	}
	for _, namespace := range []string{"kube-system", "os-framework", "os-gateway", "user-space-test"} {
		policies := append(BuildTrafficGroupIsolationBundle(namespace), BuildTrafficGroupDependencyPolicies(namespace, nil, nil)...)
		for _, policy := range policies {
			if !IsTrafficGroupManagedNP(&policy) {
				t.Fatalf("candidate policy %s/%s not protected", namespace, policy.Name)
			}
			foreign := policy.DeepCopy()
			delete(foreign.Labels, "app.kubernetes.io/managed-by")
			if IsTrafficGroupManagedNP(foreign) {
				t.Fatalf("unowned policy %s/%s claimed", namespace, policy.Name)
			}
		}
	}
	for _, meta := range []metav1.ObjectMeta{
		npMeta(coreDNSIngressName, "user-space-test"),
		npMeta(kubernetesAPIEgressName, "os-gateway"),
		npMeta("olares-traffic-group-retired", "os-framework"),
	} {
		if IsTrafficGroupManagedNP(&netv1.NetworkPolicy{ObjectMeta: meta}) {
			t.Fatalf("unexpected policy %s/%s protected", meta.Namespace, meta.Name)
		}
	}
}

func TestTenantControlPlaneAllowsOnlySystemWorkloads(t *testing.T) {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "kubernetes"},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.1",
			Ports: []corev1.ServicePort{{Name: "https", Port: 443, Protocol: corev1.ProtocolTCP}}},
	}
	for _, tc := range []struct{ namespace, key, value string }{
		{"user-system-alice", "app", "systemserver"},
		{"user-space-alice", "tier", "bfl"},
	} {
		policies := BuildTrafficGroupDependencyPolicies(tc.namespace, service, nil)
		if len(policies) != 1 || !UsesKubernetesAPIPolicy(tc.namespace) ||
			!reflect.DeepEqual(policies[0].Spec.PodSelector.MatchLabels, map[string]string{tc.key: tc.value}) ||
			!reflect.DeepEqual(policies[0].Spec.Egress, catalog.KubernetesAPIEgress(service, nil)) ||
			!IsTrafficGroupManagedNP(&policies[0]) {
			t.Fatalf("unexpected tenant Kubernetes API permit in %s: %+v", tc.namespace, policies)
		}
	}
	if UsesKubernetesAPIPolicy("third-party-alice") || len(BuildTrafficGroupDependencyPolicies("third-party-alice", service, nil)) != 0 {
		t.Fatal("a third-party namespace received the tenant API policy")
	}
}
