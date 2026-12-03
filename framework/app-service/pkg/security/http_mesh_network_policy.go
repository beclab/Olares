package security

import (
	"slices"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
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

const SettingsGatewayAppServiceIngressName = "olares-platform-settings-gateway-app-service-ingress"

const (
	tenantSystemServerAppServiceComponent = "tenant-systemserver-app-service"
	TenantSystemServerAppServiceLabel     = "traffic.olares.io/app-service-tenant"
	userSystemNamespacePrefix             = "user-system-"
)

// TenantSystemServerAppServiceIngressName identifies the separately owned tenant transport policy.
func TenantSystemServerAppServiceIngressName(tenant string) string {
	if !validSystemServerTenant(tenant) {
		return ""
	}
	return SystemServerAppServiceIngressName + "-" + tenant
}

func validSystemServerTenant(tenant string) bool {
	return len(userSystemNamespacePrefix)+len(tenant) <= 63 && len(validation.IsDNS1123Label(tenant)) == 0
}

// TenantSystemServerAppServiceIngress returns no policy for an unverified source namespace.
// The cluster-scoped owner reference lets Kubernetes remove the policy when the source disappears.
func TenantSystemServerAppServiceIngress(tenant string, owner *corev1.Namespace) netv1.NetworkPolicy {
	name := TenantSystemServerAppServiceIngressName(tenant)
	if name == "" || owner == nil || owner.UID == "" || !owner.DeletionTimestamp.IsZero() || owner.Status.Phase == corev1.NamespaceTerminating ||
		owner.Name != userSystemNamespacePrefix+tenant || owner.Labels[NamespaceTypeLabel] != Internal ||
		owner.Labels[NamespaceOwnerLabel] != tenant {
		return netv1.NetworkPolicy{}
	}
	return netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "os-framework",
			Labels: map[string]string{
				RouteControlManagedByLabel:        RouteControlManagedByValue,
				RouteControlComponentLabel:        tenantSystemServerAppServiceComponent,
				TenantSystemServerAppServiceLabel: tenant,
			},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "v1", Kind: "Namespace", Name: owner.Name, UID: owner.UID, Controller: ptr.To(true),
			}},
		},
		Spec: tenantSystemServerAppServiceIngressSpec(tenant),
	}
}

// IsTenantSystemServerAppServiceIngressOwned recognizes controller metadata even if the rules drift.
func IsTenantSystemServerAppServiceIngressOwned(np *netv1.NetworkPolicy) bool {
	if np == nil || np.Name == "" || np.Namespace != "os-framework" ||
		np.Labels[RouteControlManagedByLabel] != RouteControlManagedByValue ||
		np.Labels[RouteControlComponentLabel] != tenantSystemServerAppServiceComponent ||
		np.Annotations["meta.helm.sh/release-name"] != "" || np.Annotations["meta.helm.sh/release-namespace"] != "" ||
		np.Annotations["helm.sh/hook"] != "" || len(np.OwnerReferences) != 1 {
		return false
	}
	tenant := np.Labels[TenantSystemServerAppServiceLabel]
	owner := np.OwnerReferences[0]
	return np.Name == TenantSystemServerAppServiceIngressName(tenant) &&
		owner.APIVersion == "v1" && owner.Kind == "Namespace" && owner.Name == userSystemNamespacePrefix+tenant &&
		owner.UID != "" && ptr.Deref(owner.Controller, false) && !ptr.Deref(owner.BlockOwnerDeletion, false)
}

func tenantSystemServerAppServiceIngressSpec(tenant string) netv1.NetworkPolicySpec {
	peer := systemServerAppServicePeer(userSystemNamespacePrefix + tenant)
	peer.NamespaceSelector.MatchLabels[NamespaceTypeLabel] = Internal
	peer.NamespaceSelector.MatchLabels[NamespaceOwnerLabel] = tenant
	return appServiceAPIIngressSpec([]netv1.NetworkPolicyPeer{peer})
}

func systemServerAppServicePeer(namespace string) netv1.NetworkPolicyPeer {
	return platformPeer(namespace, map[string]string{
		"app": "systemserver", platformMeshControlPlaneLabel: MeshControlPlaneNamespace,
	})
}

func appServiceAPIIngressSpec(peers []netv1.NetworkPolicyPeer) netv1.NetworkPolicySpec {
	return netv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
			"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
		}},
		PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		Ingress:     []netv1.NetworkPolicyIngressRule{{From: peers, Ports: []netv1.NetworkPolicyPort{tcpPort(4143)}}},
	}
}

func frameworkTransportOwner(np *netv1.NetworkPolicy, name string) bool {
	if np == nil || np.Namespace != "os-framework" || np.DeletionTimestamp != nil {
		return false
	}
	if np.Name == catalog.Prefix+name {
		return np.Labels[catalog.OwnerLabel] == catalog.Owner && len(np.OwnerReferences) == 0 && np.Annotations["meta.helm.sh/release-name"] == ""
	}
	return np.Name == name && np.Annotations["meta.helm.sh/release-name"] == "os-framework" && np.Annotations["meta.helm.sh/release-namespace"] == "os-framework"
}

// IsSettingsGatewayAppServiceIngress verifies the Helm-owned Settings transport.
func IsSettingsGatewayAppServiceIngress(np *netv1.NetworkPolicy) bool {
	if !frameworkTransportOwner(np, SettingsGatewayAppServiceIngressName) {
		return false
	}
	gatewayPods := gatewayDataPlanePods("app-gateway")
	gatewayPods[platformMeshControlPlaneLabel] = MeshControlPlaneNamespace
	peer := platformPeer("os-gateway", gatewayPods)
	return apiequality.Semantic.DeepEqual(np.Spec, appServiceAPIIngressSpec([]netv1.NetworkPolicyPeer{peer}))
}

// IsMarketAppServiceIngress verifies the Helm-owned transport for the Market API caller.
func IsMarketAppServiceIngress(np *netv1.NetworkPolicy) bool {
	if !frameworkTransportOwner(np, MarketAppServiceIngressName) {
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
	if np == nil || np.Namespace != "os-framework" || !np.DeletionTimestamp.IsZero() {
		return false
	}
	if np.Name != SystemServerAppServiceIngressName && np.Name != catalog.Prefix+SystemServerAppServiceIngressName {
		return IsTenantSystemServerAppServiceIngressOwned(np) &&
			apiequality.Semantic.DeepEqual(np.Spec, tenantSystemServerAppServiceIngressSpec(np.Labels[TenantSystemServerAppServiceLabel]))
	}
	if !frameworkTransportOwner(np, SystemServerAppServiceIngressName) ||
		len(np.Spec.Ingress) != 1 || len(np.Spec.Ingress[0].From) == 0 {
		return false
	}
	var peers []netv1.NetworkPolicyPeer
	seen := make(map[string]bool)
	for _, peer := range np.Spec.Ingress[0].From {
		if peer.NamespaceSelector == nil {
			return false
		}
		namespace := peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]
		tenant, ok := strings.CutPrefix(namespace, userSystemNamespacePrefix)
		if !ok || !validSystemServerTenant(tenant) || seen[namespace] {
			return false
		}
		seen[namespace] = true
		peers = append(peers, systemServerAppServicePeer(namespace))
	}
	return apiequality.Semantic.DeepEqual(np.Spec, appServiceAPIIngressSpec(peers))
}

// HasSystemServerAppServiceIngressForTenant accepts a matching Helm peer or a
// supplemental policy owned by the current source namespace instance.
func HasSystemServerAppServiceIngressForTenant(np *netv1.NetworkPolicy, tenant string, namespaceUID types.UID) bool {
	if !validSystemServerTenant(tenant) || !IsSystemServerAppServiceIngress(np) {
		return false
	}
	if np.Name != SystemServerAppServiceIngressName && np.Name != catalog.Prefix+SystemServerAppServiceIngressName {
		return np.Labels[TenantSystemServerAppServiceLabel] == tenant && np.OwnerReferences[0].UID == namespaceUID
	}
	namespace := userSystemNamespacePrefix + tenant
	return slices.ContainsFunc(np.Spec.Ingress[0].From, func(peer netv1.NetworkPolicyPeer) bool {
		return peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == namespace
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
