package security

import (
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

var lldapServiceKey = types.NamespacedName{Namespace: "os-platform", Name: "lldap-service"}

const lldapExistingCallersIngress = "olares-platform-lldap-existing-callers-ingress"
const HeadscaleHostIngressName = "olares-platform-headscale-host-ingress"

func IsHeadscaleBootstrapPod(pod *corev1.Pod) bool {
	return pod != nil && pod.Namespace == "os-network" && pod.Spec.HostNetwork &&
		pod.Spec.ServiceAccountName == "tailscale" && pod.Labels["app"] == "tailscale"
}

// HeadscaleHostIngress keeps the existing node-network bootstrap and TLS
// control connection scoped to the node currently hosting the Tailscale Pod.
func HeadscaleHostIngress(pods []corev1.Pod) netv1.NetworkPolicy {
	return hostNetworkIngressPolicy(HeadscaleHostIngressName, "os-network",
		map[string]string{"app": "headscale"}, pods, IsHeadscaleBootstrapPod, 8000, 8443)
}

func lldapExistingCallersPolicy(service *corev1.Service) netv1.NetworkPolicy {
	pods := map[string]string{"app": "lldap"}
	policy := netv1.NetworkPolicy{
		ObjectMeta: npMeta(lldapExistingCallersIngress, lldapServiceKey.Namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: pods},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		},
	}
	tenantPod := func(namespaceType string, selector map[string]string) netv1.NetworkPolicyPeer {
		return netv1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{NamespaceTypeLabel: namespaceType}},
			PodSelector:       &metav1.LabelSelector{MatchLabels: selector},
		}
	}
	allow := func(port int32, peers ...netv1.NetworkPolicyPeer) {
		flow := platformServiceFlow{service: lldapServiceKey, to: pods, servicePort: port, targetPort: port}
		if flow.matchesService(service) {
			policy.Spec.Ingress = append(policy.Spec.Ingress, netv1.NetworkPolicyIngressRule{
				From: peers, Ports: []netv1.NetworkPolicyPort{tcpPort(port)},
			})
		}
	}
	allow(17170, platformPeer("os-framework", map[string]string{"tier": "app-service"}),
		tenantPod(UserSpace, map[string]string{"tier": "bfl"}),
		tenantPod(Internal, map[string]string{"app": "systemserver"}))
	allow(17171, platformPeer("os-framework", map[string]string{"app": "download"}),
		platformPeer("os-framework", map[string]string{"app": "system-provider"}))
	return policy
}
