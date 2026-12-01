package security

import (
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	// AppGatewayMeshNPName admits mesh peers to Linkerd CP (os-mesh) and
	// admits os-mesh into os-gateway. Chart twin:
	// framework/app-gateway/.olares/config/cluster/deploy/app-gateway-mesh-np-*.yaml
	AppGatewayMeshNPName = "olares-platform-linkerd-ingress"

	// MeshControlPlaneNamespace is where Linkerd identity/destination run.
	MeshControlPlaneNamespace = "os-mesh"
	// AppGatewayNamespace hosts app-gateway-data / EG.
	AppGatewayNamespace = "os-gateway"
)

// NewAppGatewayMeshNPOsMesh allows caller/shared/gateway peers to reach Linkerd
// control-plane ports in os-mesh (identity 8080, policy, etc.).
func NewAppGatewayMeshNPOsMesh() *netv1.NetworkPolicy {
	return &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      AppGatewayMeshNPName,
			Namespace: MeshControlPlaneNamespace,
			Labels:    appGatewayMeshNPLabels(),
		},
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress: []netv1.NetworkPolicyIngressRule{{
				From: []netv1.NetworkPolicyPeer{
					{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"kubernetes.io/metadata.name": AppGatewayNamespace,
					}}},
					{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"kubernetes.io/metadata.name": "os-mesh-viz",
					}}},
					{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						NamespaceSharedLabel: "true",
					}}},
					{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						NamespaceInClusterCallerLabel: "true",
					}}},
					platformMeshPeer("kubernetes.io/metadata.name", "os-framework", "os-platform", "os-protected"),
					platformMeshPeer(NamespaceTypeLabel, Internal, UserSpace),
				},
				Ports: appGatewayMeshNPPorts(8080, 8086, 8090, 9443, 443),
			}, {
				From: []netv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
						{Key: constants.ApplicationNameLabel, Operator: metav1.LabelSelectorOpExists},
						{Key: constants.ApplicationInstallUserLabel, Operator: metav1.LabelSelectorOpExists},
					}},
					PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"linkerd.io/control-plane-ns": MeshControlPlaneNamespace,
					}},
				}},
				Ports: appGatewayMeshNPPorts(8080, 8086, 8090),
			}},
		},
	}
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

// NewAppGatewayMeshNPOsGateway allows os-mesh proxies to reach os-gateway.
func NewAppGatewayMeshNPOsGateway() *netv1.NetworkPolicy {
	return &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      AppGatewayMeshNPName,
			Namespace: AppGatewayNamespace,
			Labels:    appGatewayMeshNPLabels(),
		},
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress: []netv1.NetworkPolicyIngressRule{{
				From: []netv1.NetworkPolicyPeer{
					{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"kubernetes.io/metadata.name": MeshControlPlaneNamespace,
					}}},
				},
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
