package security

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Traffic group label for namespace isolation (L3/L4). Cross-group HTTP must
// traverse the gateway (ViaAppGateway) or an explicitly compiled peer allow.
const (
	TrafficGroupLabel = "traffic.olares.io/group"

	TrafficGroupL4          = "l4"
	TrafficGroupOSSystem    = "os-system"
	TrafficGroupOSFramework = "os-framework"
	TrafficGroupUserSpace   = "user-space"
	TrafficGroupApp         = "app"
	TrafficGroupMesh        = "mesh"
	TrafficGroupGateway     = "gateway"
)

// InferTrafficGroup maps legacy namespace naming onto traffic groups.
func InferTrafficGroup(ns string) string {
	switch {
	case ns == "os-mesh" || ns == "linkerd" || ns == "os-app-access":
		return TrafficGroupMesh
	case ns == "os-gateway":
		return TrafficGroupGateway
	case ns == "os-network":
		// Edge L4 (shared l4-bfl-proxy) lives in os-network.
		return TrafficGroupL4
	case ns == "os-platform":
		return TrafficGroupOSSystem
	case strings.HasPrefix(ns, "os-"):
		return TrafficGroupOSFramework
	case strings.HasPrefix(ns, "user-space-"), strings.HasPrefix(ns, "user-system-"):
		return TrafficGroupUserSpace
	default:
		return TrafficGroupApp
	}
}

// LabelNamespaceTrafficGroup reconciles the group derived from the namespace name.
// It reports whether the namespace labels changed.
func LabelNamespaceTrafficGroup(ns *corev1.Namespace) bool {
	group := InferTrafficGroup(ns.Name)
	if ns.Labels[TrafficGroupLabel] == group {
		return false
	}
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	ns.Labels[TrafficGroupLabel] = group
	return true
}

func tcpPort(p int32) netv1.NetworkPolicyPort {
	proto := corev1.ProtocolTCP
	port := intstr.FromInt(int(p))
	return netv1.NetworkPolicyPort{Protocol: &proto, Port: &port}
}

func udpPort(p int32) netv1.NetworkPolicyPort {
	proto := corev1.ProtocolUDP
	port := intstr.FromInt(int(p))
	return netv1.NetworkPolicyPort{Protocol: &proto, Port: &port}
}

func npMeta(name, namespace string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:      name,
		Namespace: namespace,
		Labels: map[string]string{
			"app.kubernetes.io/managed-by": "app-service",
			"app.kubernetes.io/name":       "traffic-group",
		},
	}
}

// IsTrafficGroupManagedNP identifies the exact policies reconciled by the
// traffic-group writer, including policies created by earlier versions.
func IsTrafficGroupManagedNP(np *netv1.NetworkPolicy) bool {
	if np == nil || np.Labels["app.kubernetes.io/managed-by"] != "app-service" ||
		np.Labels["app.kubernetes.io/name"] != "traffic-group" {
		return false
	}
	switch np.Name {
	case "olares-traffic-group-same", "olares-traffic-group-from-gateway", "olares-traffic-group-from-mesh":
		return true // Recognize historical grants for removal only.
	}
	for _, policy := range BuildTrafficGroupIsolationBundle(np.Namespace) {
		if policy.Name == np.Name {
			return true
		}
	}
	for _, policy := range BuildTrafficGroupDependencyPolicies(np.Namespace, nil, nil) {
		if policy.Name == np.Name {
			return true
		}
	}
	for _, policy := range BuildPlatformTrafficPolicies(np.Namespace, nil) {
		if policy.Name == np.Name {
			return true
		}
	}
	if np.Namespace == "os-gateway" && np.Name == l4HostIngressName {
		return true
	}
	if np.Namespace == "os-network" && np.Name == HeadscaleHostIngressName {
		return true
	}
	return false
}

// NPGroupDefaultDeny returns ingress+egress deny-all baseline, retaining DNS and
// Linkerd control-plane egress so sidecars can start. Callers MUST also apply
// peer allow policies (same-group / gateway / L4) before relying on this object.
func NPGroupDefaultDeny(namespace string) netv1.NetworkPolicy {
	return netv1.NetworkPolicy{
		ObjectMeta: npMeta("olares-traffic-group-default-deny", namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress, netv1.PolicyTypeEgress},
			Ingress:     []netv1.NetworkPolicyIngressRule{},
			Egress:      append(LinkerdBootstrapEgressRules(), CoreDNSEgressRule(nil)),
		},
	}
}

// NPAllowFromL4 permits ingress from the L4 edge group into gateway (north-south).
func NPAllowFromL4(namespace string) netv1.NetworkPolicy {
	return netv1.NetworkPolicy{
		ObjectMeta: npMeta("olares-traffic-group-from-l4", namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: gatewayDataPlanePods("app-gateway")},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress: []netv1.NetworkPolicyIngressRule{{
				From:  []netv1.NetworkPolicyPeer{platformPeer("os-network", map[string]string{"app": "l4-bfl-proxy", "tier": "bfl"})},
				Ports: []netv1.NetworkPolicyPort{tcpPort(8443), tcpPort(9444)},
			}},
		},
	}
}

// BuildTrafficGroupIsolationBundle retains only the default deny and the
// gateway's two northbound listeners. Other transport belongs to explicit grants.
func BuildTrafficGroupIsolationBundle(namespace string) []netv1.NetworkPolicy {
	policies := []netv1.NetworkPolicy{NPGroupDefaultDeny(namespace)}
	if namespace == "os-gateway" {
		policies = append(policies, NPAllowFromL4(namespace))
	}
	return policies
}
