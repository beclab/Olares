package controllers

import (
	"context"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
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
		{"app-gateway-incluster-caller-ingress-np", security.AppGatewayMeshCallerNPName, security.RouteControlComponentValue},
		{"olares-platform-gateway-caller-ingress", security.AppGatewayMeshCallerNPName, security.RouteControlComponentValue},
		{"app-gateway-mesh-np", security.AppGatewayMeshCallerNPName, security.AppGatewayMeshComponentValue},
		{"olares-platform-linkerd-ingress", security.AppGatewayMeshCallerNPName, security.AppGatewayMeshComponentValue},
	},
	"os-mesh": {
		{"app-gateway-mesh-np", security.LinkerdIdentityIngressNPName, security.AppGatewayMeshComponentValue},
		{"olares-platform-linkerd-ingress", security.LinkerdIdentityIngressNPName, security.AppGatewayMeshComponentValue},
	},
	"os-network": {{"headscale-ingress", "olares-platform-headscale-ingress", security.RouteControlComponentValue}},
	"os-platform": {
		{"headscale-postgres-ingress", "olares-platform-headscale-postgres-ingress", security.RouteControlComponentValue},
		{"headscale-nats-ingress", "olares-platform-headscale-nats-ingress", security.RouteControlComponentValue},
		{"headscale-lldap-ingress", "olares-platform-headscale-lldap-ingress", security.RouteControlComponentValue},
	},
}

// Helm pre-upgrade hooks and policies created by older controllers can survive
// an upgrade. Retire only the observed revision after the replacement is visible.
func retirePlatformPolicies(ctx context.Context, c client.Client, reader client.Reader, namespace string) error {
	var shared netv1.NetworkPolicy
	if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: security.SharedLinkerdMeshIngressNPName}, &shared); err != nil {
		if client.IgnoreNotFound(err) != nil {
			return err
		}
	} else if platformPolicyOwnerMatches(&shared, &shared, security.RouteControlComponentValue) &&
		shared.UID != "" && shared.ResourceVersion != "" && len(shared.Spec.Ingress) != 0 &&
		!security.NetworkPolicyIsolatesEgress(&shared) && shared.DeletionTimestamp.IsZero() {
		if err := c.Delete(ctx, &shared, client.Preconditions{UID: &shared.UID, ResourceVersion: &shared.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}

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
		if managed := byName[catalog.Prefix+upgrade.replacement]; managed != nil && managed.Labels[catalog.OwnerLabel] == catalog.Owner {
			replacement = managed
		}
		if old == nil || replacement == nil || old.UID == "" || replacement.UID == "" ||
			old.ResourceVersion == "" || !old.DeletionTimestamp.IsZero() || !replacement.DeletionTimestamp.IsZero() {
			continue
		}
		if old.Labels[security.RouteControlManagedByLabel] == "Helm" && old.Annotations["helm.sh/hook"] == "" &&
			(upgrade.replacement == security.AppGatewayMeshCallerNPName || upgrade.replacement == security.LinkerdIdentityIngressNPName) {
			// Helm still tracks this object in its old manifest and owns removal.
			continue
		}
		if !platformPolicyReplacementMatches(old, replacement, upgrade, byName) {
			continue
		}
		if err := c.Delete(ctx, old, client.Preconditions{UID: &old.UID, ResourceVersion: &old.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

func platformPolicyReplacementMatches(old, replacement *netv1.NetworkPolicy, upgrade platformPolicyUpgrade, byName map[string]*netv1.NetworkPolicy) bool {
	var desired []*netv1.NetworkPolicy
	switch upgrade.replacement {
	case security.AppGatewayMeshCallerNPName:
		desired = []*netv1.NetworkPolicy{catalog.GatewayCallerIngress()}
	case security.LinkerdIdentityIngressNPName:
		desired = catalog.LinkerdControlPlaneIngress()
	default:
		if replacement.Name == catalog.Prefix+upgrade.replacement && replacement.Labels[catalog.OwnerLabel] == catalog.Owner && len(replacement.OwnerReferences) == 0 {
			return apiequality.Semantic.DeepEqual(old.Spec, replacement.Spec) && platformPolicyOwnerMatches(old, old, upgrade.component)
		}
		return apiequality.Semantic.DeepEqual(old.Spec, replacement.Spec) &&
			platformPolicyOwnerMatches(old, replacement, upgrade.component)
	}
	if security.NetworkPolicyIsolatesEgress(old) || !platformPolicyOwnerMatches(old, old, upgrade.component) {
		return false
	}
	// The narrower grants deliberately differ from the old policies. Check all
	// replacement objects against the same specs used by the mesh writer.
	for _, spec := range desired {
		live := byName[spec.Name]
		if !platformBootstrapPolicyMatches(live, spec) && !platformBootstrapPolicyMatches(byName[catalog.Prefix+spec.Name], spec) {
			return false
		}
	}
	return true
}

func platformBootstrapPolicyMatches(live, desired *netv1.NetworkPolicy) bool {
	if live != nil && live.Name == catalog.Prefix+desired.Name && live.Namespace == desired.Namespace && live.Labels[catalog.OwnerLabel] == catalog.Owner && live.UID != "" && live.DeletionTimestamp.IsZero() && len(live.OwnerReferences) == 0 {
		return apiequality.Semantic.DeepEqual(live.Spec, desired.Spec)
	}
	return live != nil && live.UID != "" && live.DeletionTimestamp.IsZero() &&
		live.Labels[security.RouteControlManagedByLabel] == "Helm" &&
		live.Labels[security.RouteControlComponentLabel] == security.AppGatewayMeshComponentValue &&
		live.Annotations["meta.helm.sh/release-name"] == "olares-network-bootstrap" &&
		live.Annotations["meta.helm.sh/release-namespace"] == security.MeshControlPlaneNamespace &&
		apiequality.Semantic.DeepEqual(live.Spec, desired.Spec)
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
