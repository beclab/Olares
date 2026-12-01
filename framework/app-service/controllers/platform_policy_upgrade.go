package controllers

import (
	"context"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type platformPolicyUpgrade struct {
	old, replacement, component string
}

var platformPolicyUpgrades = map[string][]platformPolicyUpgrade{
	"os-framework": {{"allow-app-gateway-caller-jwt-jwks", "olares-platform-gateway-jwks-ingress", security.CallerJWTComponentValue}},
	"os-gateway": {
		{"app-gateway-caller-jwt-jwks-egress", "olares-platform-gateway-jwks-egress", security.AppGatewayMeshComponentValue},
		{"app-gateway-incluster-caller-ingress-np", "olares-platform-gateway-caller-ingress", security.RouteControlComponentValue},
		{"app-gateway-mesh-np", security.AppGatewayMeshNPName, security.AppGatewayMeshComponentValue},
	},
	"os-mesh":    {{"app-gateway-mesh-np", security.AppGatewayMeshNPName, security.AppGatewayMeshComponentValue}},
	"os-network": {{"headscale-ingress", "olares-platform-headscale-ingress", security.RouteControlComponentValue}},
	"os-platform": {
		{"headscale-postgres-ingress", "olares-platform-headscale-postgres-ingress", security.RouteControlComponentValue},
		{"headscale-nats-ingress", "olares-platform-headscale-nats-ingress", security.RouteControlComponentValue},
		{"headscale-lldap-ingress", "olares-platform-headscale-lldap-ingress", security.RouteControlComponentValue},
	},
}

// Helm pre-upgrade hooks and policies created by older controllers can survive
// an upgrade. Retire only the observed revision after its twin is available.
func retirePlatformPolicies(ctx context.Context, c client.Client, reader client.Reader, namespace string) error {
	upgrades := platformPolicyUpgrades[namespace]
	if len(upgrades) == 0 {
		return nil
	}
	var list netv1.NetworkPolicyList
	if err := reader.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return err
	}
	byName := make(map[string]*netv1.NetworkPolicy, len(list.Items))
	for i := range list.Items {
		np := &list.Items[i]
		byName[np.Name] = np
	}
	for _, upgrade := range upgrades {
		old, replacement := byName[upgrade.old], byName[upgrade.replacement]
		if old == nil || replacement == nil || old.UID == "" || replacement.UID == "" ||
			old.ResourceVersion == "" || !old.DeletionTimestamp.IsZero() || !replacement.DeletionTimestamp.IsZero() ||
			!apiequality.Semantic.DeepEqual(old.Spec, replacement.Spec) {
			continue
		}
		if !platformPolicyOwnerMatches(old, replacement, upgrade.component) {
			continue
		}
		if err := c.Delete(ctx, old, client.Preconditions{UID: &old.UID, ResourceVersion: &old.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

// Keep the namespace sweep from racing Helm or deleting an older revision
// before its verified replacement is present.
func isPlatformUpgradePolicy(np *netv1.NetworkPolicy) bool {
	for _, upgrade := range platformPolicyUpgrades[np.Namespace] {
		if np.Name == upgrade.old || np.Name == upgrade.replacement {
			return platformPolicyOwnerMatches(np, np, upgrade.component)
		}
	}
	return false
}

func platformPolicyOwnerMatches(old, replacement *netv1.NetworkPolicy, component string) bool {
	for _, np := range []*netv1.NetworkPolicy{old, replacement} {
		if len(np.OwnerReferences) != 0 || np.Labels[security.RouteControlComponentLabel] != component {
			return false
		}
		switch np.Labels[security.RouteControlManagedByLabel] {
		case security.RouteControlManagedByValue:
		case "Helm":
			if np.Annotations["meta.helm.sh/release-name"] == "" ||
				np.Annotations["meta.helm.sh/release-name"] != replacement.Annotations["meta.helm.sh/release-name"] ||
				np.Annotations["meta.helm.sh/release-namespace"] != replacement.Annotations["meta.helm.sh/release-namespace"] {
				return false
			}
		default:
			return false
		}
	}
	return true
}
