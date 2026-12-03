package networkpolicy

import (
	"cmp"
	"maps"
	"net/netip"
	"slices"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func ClusterIPs(service *corev1.Service) []string {
	if len(service.Spec.ClusterIPs) > 0 {
		return service.Spec.ClusterIPs
	}
	return []string{service.Spec.ClusterIP}
}

func ExactIPCIDR(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() {
		return ""
	}
	ip = ip.Unmap()
	return netip.PrefixFrom(ip, ip.BitLen()).String()
}

// CoreDNSEgressRule allows only DNS to CoreDNS Pods and its verified Service IPs.
func CoreDNSEgressRule(service *corev1.Service) netv1.NetworkPolicyEgressRule {
	udpProtocol, port := corev1.ProtocolUDP, intstr.FromInt32(53)
	selector := map[string]string{"k8s-app": "kube-dns"}
	rule := netv1.NetworkPolicyEgressRule{
		To:    []netv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: metav1.NamespaceSystem}}, PodSelector: &metav1.LabelSelector{MatchLabels: selector}}},
		Ports: []netv1.NetworkPolicyPort{TCP(53), {Protocol: &udpProtocol, Port: &port}},
	}
	if service == nil || service.Namespace != metav1.NamespaceSystem || service.Name != "coredns" ||
		!service.DeletionTimestamp.IsZero() || service.Spec.Type != corev1.ServiceTypeClusterIP ||
		!maps.Equal(service.Spec.Selector, selector) {
		return rule
	}
	var tcp, udp bool
	for _, port := range service.Spec.Ports {
		if port.Port != 53 || (port.TargetPort != intstr.FromInt32(53) && port.TargetPort != intstr.FromInt32(0)) {
			continue
		}
		switch port.Protocol {
		case corev1.ProtocolTCP:
			tcp = true
		case corev1.ProtocolUDP:
			udp = true
		}
	}
	if tcp && udp {
		for _, ip := range ClusterIPs(service) {
			if cidr := ExactIPCIDR(ip); cidr != "" {
				rule.To = append(rule.To, netv1.NetworkPolicyPeer{IPBlock: &netv1.IPBlock{CIDR: cidr}})
			}
		}
	}
	return rule
}

// KubernetesAPIEgress allows only the discovered HTTPS addresses and their own
// ports, on both sides of Service DNAT. Missing or invalid data grants nothing.
func KubernetesAPIEgress(service *corev1.Service, endpoints *corev1.Endpoints) []netv1.NetworkPolicyEgressRule {
	if service == nil || service.Namespace != "default" || service.Name != "kubernetes" ||
		!service.DeletionTimestamp.IsZero() || service.Spec.Type != corev1.ServiceTypeClusterIP ||
		len(service.Spec.Selector) != 0 {
		return nil
	}

	type destination struct {
		cidr string
		port int32
	}
	destinations := make(map[destination]struct{})
	add := func(address string, port int32) {
		if cidr := ExactIPCIDR(address); cidr != "" && port >= 1 && port <= 65535 {
			destinations[destination{cidr, port}] = struct{}{}
		}
	}
	for _, port := range service.Spec.Ports {
		if port.Name == "https" && port.Protocol == corev1.ProtocolTCP {
			for _, address := range ClusterIPs(service) {
				add(address, port.Port)
			}
		}
	}
	if len(destinations) == 0 {
		return nil
	}
	if endpoints != nil && endpoints.Name == service.Name && endpoints.Namespace == service.Namespace &&
		endpoints.DeletionTimestamp.IsZero() {
		for _, subset := range endpoints.Subsets {
			for _, port := range subset.Ports {
				if port.Name == "https" && port.Protocol == corev1.ProtocolTCP {
					for _, address := range subset.Addresses {
						add(address.IP, port.Port)
					}
				}
			}
		}
	}

	ordered := make([]destination, 0, len(destinations))
	for target := range destinations {
		ordered = append(ordered, target)
	}
	slices.SortFunc(ordered, func(a, b destination) int {
		if byAddress := cmp.Compare(a.cidr, b.cidr); byAddress != 0 {
			return byAddress
		}
		return cmp.Compare(a.port, b.port)
	})
	rules := make([]netv1.NetworkPolicyEgressRule, 0, len(ordered))
	for _, target := range ordered {
		rules = append(rules, netv1.NetworkPolicyEgressRule{
			To:    []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: target.cidr}}},
			Ports: []netv1.NetworkPolicyPort{TCP(target.port)},
		})
	}
	return rules
}

// KubernetesAPIDestinationsReady requires both sides of Service DNAT before
// isolating bootstrap clients, including the controller performing the write.
func KubernetesAPIDestinationsReady(service *corev1.Service, endpoints *corev1.Endpoints) bool {
	if len(KubernetesAPIEgress(service, nil)) == 0 || endpoints == nil ||
		endpoints.Name != service.Name || endpoints.Namespace != service.Namespace || !endpoints.DeletionTimestamp.IsZero() {
		return false
	}
	for _, subset := range endpoints.Subsets {
		for _, port := range subset.Ports {
			if port.Protocol != corev1.ProtocolTCP || port.Name != "https" || port.Port <= 0 || port.Port > 65535 {
				continue
			}
			for _, address := range subset.Addresses {
				if ExactIPCIDR(address.IP) != "" {
					return true
				}
			}
		}
	}
	return false
}

// ControlPlaneBootstrapPolicies uses individual API addresses before Linkerd
// or Olares CRDs exist. RBAC still authorizes each request at the API server.
func ControlPlaneBootstrapPolicies(namespace string, service *corev1.Service, endpoints *corev1.Endpoints) []netv1.NetworkPolicy {
	apiEgressPolicy := func(name string, selector map[string]string, rules []netv1.NetworkPolicyEgressRule) netv1.NetworkPolicy {
		return netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{OwnerLabel: Owner}},
			Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress}, PodSelector: metav1.LabelSelector{MatchLabels: selector}, Egress: rules}}
	}
	rules := KubernetesAPIEgress(service, endpoints)
	switch namespace {
	case "kube-system":
		return []netv1.NetworkPolicy{apiEgressPolicy("controller-api", map[string]string{"app.kubernetes.io/name": "olares-network-policy"}, rules)}
	case "os-mesh":
		p := apiEgressPolicy("linkerd-certificate-api", map[string]string{"app.kubernetes.io/name": "app-gateway"}, rules)
		p.Spec.PodSelector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "app.kubernetes.io/component", Operator: metav1.LabelSelectorOpIn, Values: []string{"linkerd-pki-init", "linkerd-webhook-certgen"}}}
		return []netv1.NetworkPolicy{p}
	case "os-framework":
		dns := CoreDNSEgressRule(nil)
		self := netv1.NetworkPolicyEgressRule{To: []netv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "app-admission"}}}}, Ports: []netv1.NetworkPolicyPort{TCP(8433)}}
		return []netv1.NetworkPolicy{apiEgressPolicy("admission-api", map[string]string{"tier": "app-admission"}, append(rules, dns, self))}
	}
	return nil
}
