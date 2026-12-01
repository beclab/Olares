package controllers

import (
	"context"
	"fmt"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const namespaceDenyIngress = "olares-namespace-default-deny-ingress"

func usesExplicitNamespaceIngress(ns *corev1.Namespace) bool {
	if security.IsUnderLayerNamespace(ns.Name) || security.IsOSSystemNamespace(ns.Name) || security.IsOSNetworkNamespace(ns.Name) || security.IsOSProtectedNamespace(ns.Name) || security.IsUserSpaceNamespaces(ns.Name) || security.IsUserSystemNamespaces(ns.Name) {
		return true
	}
	shared, exists := ns.Labels[security.NamespaceSharedLabel]
	return ns.Labels[security.NamespaceMiddlewareLabel] != "true" && ns.Labels[constants.AppSharedLabel] != constants.AppSharedTrue && ns.Labels[security.NamespaceOwnerLabel] == "" && (!exists || shared == "false")
}

func broadTrafficGroupIngress(name string) bool {
	switch name {
	case "olares-traffic-group-same", "olares-traffic-group-from-mesh", "olares-traffic-group-from-gateway":
		return true
	}
	return false
}

func (r *NetworkPolicyReconciler) reconcileExplicitNamespaceIngress(ctx context.Context, ns *corev1.Namespace) error {
	reader := r.ReadinessReader
	if reader == nil {
		reader = r.Client
	}
	var bootstrap []*netv1.NetworkPolicy
	switch ns.Name {
	case security.MeshControlPlaneNamespace:
		bootstrap = security.LinkerdBootstrapIngressPolicies()
	case security.AppGatewayNamespace:
		bootstrap = []*netv1.NetworkPolicy{security.NewAppGatewayMeshNPOsGateway()}
	}
	for _, desired := range bootstrap {
		var live netv1.NetworkPolicy
		key := client.ObjectKeyFromObject(desired)
		if err := reader.Get(ctx, key, &live); err != nil {
			return fmt.Errorf("verify installer-owned NetworkPolicy %s: %w", key, err)
		}
		if !platformBootstrapPolicyMatches(&live, desired) {
			return fmt.Errorf("installer-owned NetworkPolicy %s differs from the bootstrap contract", key)
		}
	}
	if err := r.reconcilePlatformDependencies(ctx, ns.Name, true, true); err != nil {
		return err
	}
	deny := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: namespaceDenyIngress, Namespace: ns.Name, Labels: map[string]string{security.RouteControlManagedByLabel: security.RouteControlManagedByValue}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	var current netv1.NetworkPolicy
	key := client.ObjectKeyFromObject(deny)
	if err := reader.Get(ctx, key, &current); client.IgnoreNotFound(err) != nil {
		return err
	} else if err != nil {
		if err := r.Create(ctx, deny); err != nil {
			return err
		}
	} else {
		if current.Labels[security.RouteControlManagedByLabel] != security.RouteControlManagedByValue || !current.DeletionTimestamp.IsZero() {
			return fmt.Errorf("unexpected owner or terminating namespace ingress policy %s", key)
		}
		if !apiequality.Semantic.DeepEqual(current.Spec, deny.Spec) {
			current.Spec = deny.Spec
			if err := r.Update(ctx, &current); err != nil {
				return err
			}
		}
	}
	if err := reader.Get(ctx, key, &current); err != nil {
		return err
	}
	if !current.DeletionTimestamp.IsZero() || !apiequality.Semantic.DeepEqual(current.Spec, deny.Spec) {
		return fmt.Errorf("namespace ingress baseline %s is not current", key)
	}
	var live netv1.NetworkPolicyList
	if err := reader.List(ctx, &live, client.InNamespace(ns.Name)); err != nil {
		return err
	}
	for _, np := range live.Items {
		legacy := np.Name
		if role, ok := strings.CutPrefix(np.Name, "olares-namespace-"); ok && strings.HasSuffix(role, "-ingress") {
			legacy = strings.TrimSuffix(role, "-ingress") + "-np"
		}
		ownedLegacy := security.NamespaceIngressPolicyName(legacy) != legacy && np.Labels[security.RouteControlManagedByLabel] == "" && len(np.OwnerReferences) == 0 && np.Annotations["helm.sh/hook"] == "" && np.Annotations["meta.helm.sh/release-name"] == ""
		if !ownedLegacy && !(broadTrafficGroupIngress(np.Name) && security.IsTrafficGroupManagedNP(&np)) {
			continue
		}
		if security.NetworkPolicyIsolatesEgress(&np) {
			return fmt.Errorf("expected ingress-only NetworkPolicy %s/%s", np.Namespace, np.Name)
		}
		if err := r.Delete(ctx, &np, client.Preconditions{UID: &np.UID, ResourceVersion: &np.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}
