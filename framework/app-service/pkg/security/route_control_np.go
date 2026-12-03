package security

import (
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	netv1 "k8s.io/api/networking/v1"
)

const (
	// Preserve the original projection labels across controller restarts and releases.
	RouteControlManagedByLabel = "app.kubernetes.io/managed-by"
	RouteControlManagedByValue = "app-service"
	// RouteControlComponentLabel identifies the policy family.
	RouteControlComponentLabel = "app.kubernetes.io/component"
	RouteControlComponentValue = "route-control"
	// CallerJWTComponentValue identifies the caller JWT ingress policy.
	CallerJWTComponentValue = "caller-jwt"
	// AppGatewayMeshComponentValue identifies mesh policies from older installations.
	AppGatewayMeshComponentValue  = "linkerd-mesh"
	AccessTransportComponentValue = "access-transport"
	MarketTenantComponentValue    = "market-tenant"
	MarketTenantLabel             = "traffic.olares.io/market-tenant"
)

// IsRouteControlManagedNP identifies the route projection family.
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

// IsAppServiceManagedExternalNP recognizes projections outside the legacy
// namespace sweep, including their historical Helm ownership labels.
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
