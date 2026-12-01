package security

import (
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	LinkerdIdentityIngressNPName  = "olares-platform-linkerd-identity"
	LinkerdDiscoveryIngressNPName = "olares-platform-linkerd-discovery"

	// AppGatewayMeshCallerNPName admits meshed callers to the Envoy data plane.
	AppGatewayMeshCallerNPName = "olares-platform-gateway-mesh-callers"

	// MeshControlPlaneNamespace is where Linkerd identity/destination run.
	MeshControlPlaneNamespace = "os-mesh"
	// AppGatewayNamespace hosts app-gateway-data / EG.
	AppGatewayNamespace = "os-gateway"
)

type linkerdBootstrapTarget struct {
	name, component string
	ports           []int32
}

var linkerdBootstrapTargets = []linkerdBootstrapTarget{
	{LinkerdIdentityIngressNPName, "identity", []int32{8080}},
	{LinkerdDiscoveryIngressNPName, "destination", []int32{8086, 8090}},
}

func LinkerdBootstrapEgressRules() []netv1.NetworkPolicyEgressRule {
	var rules []netv1.NetworkPolicyEgressRule
	for _, target := range linkerdBootstrapTargets {
		rules = append(rules, netv1.NetworkPolicyEgressRule{
			To: []netv1.NetworkPolicyPeer{platformPeer(MeshControlPlaneNamespace, map[string]string{
				"linkerd.io/control-plane-component": target.component,
			})},
			Ports: appGatewayMeshNPPorts(target.ports...),
		})
	}
	return rules
}

// LinkerdBootstrapIngressPolicies targets only the control-plane workloads
// that issue identity and deliver discovery and policy to proxies.
func LinkerdBootstrapIngressPolicies() []*netv1.NetworkPolicy {
	peers := []netv1.NetworkPolicyPeer{
		{
			NamespaceSelector: &metav1.LabelSelector{},
			PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
				platformMeshControlPlaneLabel: MeshControlPlaneNamespace,
			}},
		},
		platformMeshPeer("kubernetes.io/metadata.name", "os-framework", "os-platform", "os-protected"),
		platformMeshPeer(NamespaceTypeLabel, Internal, UserSpace),
	}
	var policies []*netv1.NetworkPolicy
	for _, target := range linkerdBootstrapTargets {
		policies = append(policies, &netv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name: target.name, Namespace: MeshControlPlaneNamespace, Labels: appGatewayMeshNPLabels(),
			},
			Spec: netv1.NetworkPolicySpec{
				PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
					"linkerd.io/control-plane-component": target.component,
					platformMeshControlPlaneLabel:        MeshControlPlaneNamespace,
				}},
				PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
				Ingress: []netv1.NetworkPolicyIngressRule{{
					From: peers, Ports: appGatewayMeshNPPorts(target.ports...),
				}},
			},
		})
	}
	return policies
}

// platformMeshPeer admits opted-in platform pods to the mesh control plane.
func platformMeshPeer(namespaceLabel string, values ...string) netv1.NetworkPolicyPeer {
	return netv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key: namespaceLabel, Operator: metav1.LabelSelectorOpIn, Values: values,
		}}},
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
			"traffic.olares.io/platform-mesh": "true",
		}},
	}
}

// NewAppGatewayMeshNPOsGateway allows enrolled callers to reach the Envoy
// data plane through the Linkerd inbound proxy. Entry mTLS, xDS, and webhook
// traffic have their own policies.
func NewAppGatewayMeshNPOsGateway() *netv1.NetworkPolicy {
	selector := gatewayDataPlanePods("app-gateway")
	selector[platformMeshControlPlaneLabel] = MeshControlPlaneNamespace
	caller := &metav1.LabelSelector{MatchLabels: map[string]string{
		platformMeshControlPlaneLabel: MeshControlPlaneNamespace,
	}}
	return &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      AppGatewayMeshCallerNPName,
			Namespace: AppGatewayNamespace,
			Labels:    appGatewayMeshNPLabels(),
		},
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: selector},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress: []netv1.NetworkPolicyIngressRule{{
				From: []netv1.NetworkPolicyPeer{
					{
						NamespaceSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
							Key: NamespaceOwnerLabel, Operator: metav1.LabelSelectorOpExists,
						}}},
						PodSelector: caller,
					},
					{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
							NamespaceTypeLabel: "system",
						}},
						PodSelector: caller,
					},
				},
				Ports: appGatewayMeshNPPorts(4143),
			}},
		},
	}
}

func appGatewayMeshNPLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":   "app-gateway",
		RouteControlComponentLabel: AppGatewayMeshComponentValue,
		RouteControlManagedByLabel: RouteControlManagedByValue,
	}
}

func appGatewayMeshNPPorts(ports ...int32) []netv1.NetworkPolicyPort {
	tcp := corev1.ProtocolTCP
	out := make([]netv1.NetworkPolicyPort, 0, len(ports))
	for _, p := range ports {
		port := intstr.FromInt32(p)
		out = append(out, netv1.NetworkPolicyPort{Protocol: &tcp, Port: &port})
	}
	return out
}
