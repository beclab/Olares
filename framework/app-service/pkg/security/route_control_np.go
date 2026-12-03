package security

import (
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	netv1 "k8s.io/api/networking/v1"
)

const (
	// RouteControlManagedByLabel marks NetworkPolicies owned by app-service
	// routecontrol reconcilers (not security-controller templates).
	RouteControlManagedByLabel = "app.kubernetes.io/managed-by"
	RouteControlManagedByValue = "app-service"
	// RouteControlComponentLabel distinguishes routecontrol NP from other
	// app-service writers (webhooks, etc.).
	RouteControlComponentLabel = "app.kubernetes.io/component"
	RouteControlComponentValue = "route-control"
	// CallerJWTComponentValue marks NetworkPolicies owned by the caller JWT issuer.
	CallerJWTComponentValue = "caller-jwt"
	// AppGatewayMeshComponentValue identifies mesh policies from older installations.
	AppGatewayMeshComponentValue  = "linkerd-mesh"
	AccessTransportComponentValue = "access-transport"
	MarketTenantComponentValue    = "market-tenant"
	MarketTenantLabel             = "traffic.olares.io/market-tenant"
)

// IsRouteControlManagedNP reports whether np is owned by routecontrol and must
// not be deleted by security-controller namespace sweeps.
func IsRouteControlManagedNP(np *netv1.NetworkPolicy) bool {
	if np == nil || np.Labels == nil {
		return false
	}
	return np.Labels[RouteControlManagedByLabel] == RouteControlManagedByValue &&
		np.Labels[RouteControlComponentLabel] == RouteControlComponentValue
}

// IsCallerJWTManagedNP reports whether np is owned by the caller JWT issuer
// (JWKS ingress allow-list for Envoy Gateway).
func IsCallerJWTManagedNP(np *netv1.NetworkPolicy) bool {
	if np == nil || np.Labels == nil {
		return false
	}
	return np.Labels[RouteControlManagedByLabel] == RouteControlManagedByValue &&
		np.Labels[RouteControlComponentLabel] == CallerJWTComponentValue
}

// IsAppGatewayMeshManagedNP reports whether np is the static mesh NP that admits
// callers to Linkerd CP / os-gateway (must not be pruned by security-controller).
func IsAppGatewayMeshManagedNP(np *netv1.NetworkPolicy) bool {
	if np == nil || np.Labels == nil {
		return false
	}
	return np.Labels[RouteControlManagedByLabel] == RouteControlManagedByValue &&
		np.Labels[RouteControlComponentLabel] == AppGatewayMeshComponentValue
}

// IsAppServiceManagedExternalNP reports whether a different controller or Helm
// owns the policy and the security-controller namespace sweep must preserve it.
func IsAppServiceManagedExternalNP(np *netv1.NetworkPolicy) bool {
	return (np != nil && np.Labels[catalog.OwnerLabel] == catalog.Owner && strings.HasPrefix(np.Name, catalog.Prefix)) || IsRouteControlManagedNP(np) || IsCallerJWTManagedNP(np) || IsAppGatewayMeshManagedNP(np) ||
		IsTenantSystemServerAppServiceIngressOwned(np) ||
		(np != nil && np.Namespace == "os-framework" && np.Name == "auth-backend-http-mesh" &&
			np.Labels[RouteControlManagedByLabel] == "Helm" &&
			np.Labels[RouteControlComponentLabel] == "auth-backend-http-mesh") ||
		(np != nil && np.Namespace == "os-framework" && np.Name == "market-backend-mtls-ingress" &&
			np.Labels[RouteControlManagedByLabel] == "Helm" &&
			np.Labels[RouteControlComponentLabel] == "market-backend-mtls") ||
		(np != nil && np.Namespace == "os-framework" &&
			np.Labels[RouteControlManagedByLabel] == RouteControlManagedByValue &&
			np.Labels[RouteControlComponentLabel] == MarketTenantComponentValue &&
			np.Labels[MarketTenantLabel] != "" && np.Name == "market-backend-tenant-"+np.Labels[MarketTenantLabel]) ||
		(np != nil && np.Labels[RouteControlManagedByLabel] == "access-policy" &&
			np.Labels[RouteControlComponentLabel] == AccessTransportComponentValue &&
			np.Labels["access.olares.io/policy"] != "" && strings.HasPrefix(np.Name, "grant-") &&
			(strings.HasSuffix(np.Name, "-transport-target-egress") || strings.HasSuffix(np.Name, "-transport-target-ingress") ||
				strings.HasSuffix(np.Name, "-transport-gateway-ingress") || strings.HasSuffix(np.Name, "-transport-gateway-egress")))
}
