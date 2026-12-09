package security

import netv1 "k8s.io/api/networking/v1"

const (
	LinkerdIdentityIngressNPName = "olares-platform-linkerd-identity"

	// AppGatewayMeshCallerNPName admits meshed callers to the Envoy data plane.
	AppGatewayMeshCallerNPName = "olares-platform-gateway-mesh-callers"

	// MeshControlPlaneNamespace is where Linkerd identity/destination run.
	MeshControlPlaneNamespace = "os-mesh"
	// AppGatewayNamespace hosts app-gateway-data / EG.
	AppGatewayNamespace = "os-gateway"
)

// LinkerdBootstrapEgressRules permits the identity and discovery endpoints used by proxies.
func LinkerdBootstrapEgressRules() []netv1.NetworkPolicyEgressRule {
	rule := func(component string, ports ...netv1.NetworkPolicyPort) netv1.NetworkPolicyEgressRule {
		return netv1.NetworkPolicyEgressRule{
			To: []netv1.NetworkPolicyPeer{platformPeer(MeshControlPlaneNamespace, map[string]string{
				"linkerd.io/control-plane-component": component,
			})},
			Ports: ports,
		}
	}
	return []netv1.NetworkPolicyEgressRule{
		rule("identity", tcpPort(8080)),
		rule("destination", tcpPort(8086), tcpPort(8090)),
	}
}
