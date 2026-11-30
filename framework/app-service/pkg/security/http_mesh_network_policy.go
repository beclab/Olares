package security

import (
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const HTTPMeshNetworkPolicyName = "olares-http-mesh"

// HTTPMeshNetworkPolicy is the converged transport policy for a dedicated HTTP
// mesh namespace. Apply only after verifying that the installed CNI observes
// the inbound proxy port and that every listener requires Linkerd authorization.
// Native and platform dependencies are owned by their separate policies.
func HTTPMeshNetworkPolicy(namespace string, dns *corev1.Service) netv1.NetworkPolicy {
	peers := []netv1.NetworkPolicyPeer{{
		NamespaceSelector: &metav1.LabelSelector{},
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
			"linkerd.io/control-plane-ns": MeshControlPlaneNamespace,
		}},
	}}
	proxyPort := []netv1.NetworkPolicyPort{tcpPort(4143)}
	return netv1.NetworkPolicy{
		ObjectMeta: npMeta(HTTPMeshNetworkPolicyName, namespace),
		Spec: netv1.NetworkPolicySpec{
			// Unknown or newly scheduled Pods are isolated by default.
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress, netv1.PolicyTypeEgress},
			Ingress:     []netv1.NetworkPolicyIngressRule{{From: peers, Ports: proxyPort}},
			Egress: []netv1.NetworkPolicyEgressRule{
				{To: peers, Ports: proxyPort},
				CoreDNSEgressRule(dns),
				{To: []netv1.NetworkPolicyPeer{platformPeer(MeshControlPlaneNamespace,
					map[string]string{"linkerd.io/control-plane-component": "identity"})}, Ports: []netv1.NetworkPolicyPort{tcpPort(8080)}},
				{To: []netv1.NetworkPolicyPeer{platformPeer(MeshControlPlaneNamespace,
					map[string]string{"linkerd.io/control-plane-component": "destination"})}, Ports: []netv1.NetworkPolicyPort{tcpPort(8086), tcpPort(8090)}},
			},
		},
	}
}
