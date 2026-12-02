package security

import (
	"slices"
	"strings"

	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

func NetworkPolicyIsolatesEgress(np *netv1.NetworkPolicy) bool {
	return slices.Contains(np.Spec.PolicyTypes, netv1.PolicyTypeEgress) ||
		(len(np.Spec.PolicyTypes) == 0 && len(np.Spec.Egress) > 0)
}

func IsProjectedHTTPTransport(np *netv1.NetworkPolicy) bool {
	if NetworkPolicyIsolatesEgress(np) {
		return false
	}
	if IsRouteControlManagedNP(np) {
		// Auth projections can contain DNS, database and xDS bootstrap rules.
		return np.Name == SharedLinkerdMeshIngressNPName ||
			(strings.HasPrefix(np.Name, "olares-route-") && strings.HasSuffix(np.Name, "-http-ingress"))
	}
	return np.Labels[RouteControlManagedByLabel] == "access-policy" &&
		np.Labels[RouteControlComponentLabel] == AccessTransportComponentValue &&
		IsAppServiceManagedExternalNP(np) && strings.HasSuffix(np.Name, "-ingress")
}

func IsLegacyNamespaceHTTPPolicy(np *netv1.NetworkPolicy) bool {
	switch np.Name {
	case "app-np", "others-np", "olares-namespace-others-ingress", "shared-np", SharedEntranceNetworkPolicyName:
		return len(np.Spec.Egress) == 0 && !slices.Contains(np.Spec.PolicyTypes, netv1.PolicyTypeEgress)
	case "olares-traffic-group-default-deny", "olares-traffic-group-same", "olares-traffic-group-from-gateway", "olares-traffic-group-from-mesh":
		return IsTrafficGroupManagedNP(np)
	default:
		return false
	}
}

// HasHTTPMeshTransport verifies the ingress contract, including the absence of egress isolation.
func HasHTTPMeshTransport(np *netv1.NetworkPolicy) bool {
	return apiequality.Semantic.DeepEqual(np.Spec, HTTPMeshNetworkPolicy(np.Namespace).Spec)
}

const HTTPMeshNetworkPolicyName = "olares-http-mesh"

const MarketAppServiceIngressName = "olares-platform-market-app-service-ingress"

const SystemServerAppServiceIngressName = "olares-platform-systemserver-app-service-ingress"

// IsMarketAppServiceIngress verifies the Helm-owned transport for the Market API caller.
func IsMarketAppServiceIngress(np *netv1.NetworkPolicy) bool {
	if np.Name != MarketAppServiceIngressName || np.Namespace != "os-framework" ||
		np.Annotations["meta.helm.sh/release-name"] != "os-framework" ||
		np.Annotations["meta.helm.sh/release-namespace"] != "os-framework" {
		return false
	}
	return apiequality.Semantic.DeepEqual(np.Spec, netv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
			"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
		}},
		PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		Ingress: []netv1.NetworkPolicyIngressRule{{
			From: []netv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
				"app": "appstore", "linkerd.io/control-plane-ns": MeshControlPlaneNamespace,
			}}}},
			Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
		}},
	})
}

// IsSystemServerAppServiceIngress checks the transport grant. Linkerd still
// authenticates the system-server identity and authorizes the tenant's routes.
func IsSystemServerAppServiceIngress(np *netv1.NetworkPolicy) bool {
	if np.Name != SystemServerAppServiceIngressName || np.Namespace != "os-framework" ||
		np.Annotations["meta.helm.sh/release-name"] != "os-framework" ||
		np.Annotations["meta.helm.sh/release-namespace"] != "os-framework" ||
		!np.DeletionTimestamp.IsZero() || len(np.Spec.Ingress) != 1 || len(np.Spec.Ingress[0].From) == 0 {
		return false
	}
	var peers []netv1.NetworkPolicyPeer
	seen := make(map[string]bool)
	for _, peer := range np.Spec.Ingress[0].From {
		if peer.NamespaceSelector == nil {
			return false
		}
		namespace := peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]
		tenant, ok := strings.CutPrefix(namespace, "user-system-")
		if !ok || len(namespace) > 63 || len(validation.IsDNS1123Label(tenant)) != 0 || seen[namespace] {
			return false
		}
		seen[namespace] = true
		peers = append(peers, platformPeer(namespace, map[string]string{
			"app": "systemserver", platformMeshControlPlaneLabel: MeshControlPlaneNamespace,
		}))
	}
	return apiequality.Semantic.DeepEqual(np.Spec, netv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
			"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
		}},
		PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		Ingress:     []netv1.NetworkPolicyIngressRule{{From: peers, Ports: []netv1.NetworkPolicyPort{tcpPort(4143)}}},
	})
}

// HTTPMeshNetworkPolicy is the converged transport policy for a dedicated HTTP
// mesh namespace. Apply only after verifying that the installed CNI observes
// the inbound proxy port and that every listener requires Linkerd authorization.
// Existing egress, native and platform dependencies remain separately owned.
func HTTPMeshNetworkPolicy(namespace string) netv1.NetworkPolicy {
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
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress:     []netv1.NetworkPolicyIngressRule{{From: peers, Ports: proxyPort}},
		},
	}
}
