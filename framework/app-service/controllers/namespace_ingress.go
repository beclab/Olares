package controllers

import (
	"context"
	"fmt"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const namespaceDenyIngress = catalog.NamespaceDenyIngress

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
	if ns.Name == catalog.GPUNamespace {
		var policies netv1.NetworkPolicyList
		if err := reader.List(ctx, &policies, client.InNamespace(ns.Name)); err != nil {
			return err
		}
		for i := range policies.Items {
			p := &policies.Items[i]
			if catalog.RetiredGPUIngress(p) && p.DeletionTimestamp == nil {
				if err := r.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}); client.IgnoreNotFound(err) != nil {
					return err
				}
			}
		}
		return nil
	}
	deny := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: namespaceDenyIngress, Namespace: ns.Name, Labels: map[string]string{security.RouteControlManagedByLabel: catalog.Owner, catalog.PolicyClassLabel: "default-deny"}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	// Protect newly created namespaces even when optional policy sources are
	// temporarily unavailable. On upgrade, stage grants for existing workloads
	// before a previously unisolated namespace receives its first baseline.
	var existing netv1.NetworkPolicy
	if err := reader.Get(ctx, client.ObjectKeyFromObject(deny), &existing); client.IgnoreNotFound(err) != nil {
		return err
	} else if err != nil {
		var pods corev1.PodList
		if err := reader.List(ctx, &pods, client.InNamespace(ns.Name), client.Limit(1)); err != nil {
			return err
		}
		if len(pods.Items) == 0 {
			if err := r.ensureIngressDeny(ctx, reader, deny); err != nil {
				return err
			}
		}
	}
	if err := r.reconcileCatalog(ctx, reader, ns); err != nil {
		return err
	}
	if err := r.reconcilePlatformDependencies(ctx, ns.Name); err != nil {
		return err
	}
	if ns.Name == "os-framework" {
		// The legacy chart used a separate control-plane webhook ingress.
		// Its replacement references addresses discovered from Kubernetes.
		var old, replacement netv1.NetworkPolicy
		key := client.ObjectKey{Namespace: ns.Name, Name: "olares-bootstrap-app-admission-api-ingress"}
		if err := reader.Get(ctx, key, &old); client.IgnoreNotFound(err) != nil {
			return err
		} else if err == nil && old.UID != "" &&
			old.Labels[catalog.OwnerLabel] == "Helm" && old.Annotations["meta.helm.sh/release-name"] == "olares-network-bootstrap" &&
			old.Annotations["meta.helm.sh/release-namespace"] == "os-mesh" && len(old.OwnerReferences) == 0 {
			key.Name = "olares-platform-webhook-app-admission"
			if err := reader.Get(ctx, key, &replacement); err != nil {
				return err
			}
			if !security.IsTrafficGroupManagedNP(&replacement) || len(replacement.Spec.Ingress) == 0 || replacement.DeletionTimestamp != nil {
				return fmt.Errorf("waiting for verified app-admission webhook sources")
			}
			if err := r.Delete(ctx, &old, client.Preconditions{UID: &old.UID, ResourceVersion: &old.ResourceVersion}); client.IgnoreNotFound(err) != nil {
				return err
			}
		}
	}
	return r.ensureIngressDeny(ctx, reader, deny)
}

func (r *NetworkPolicyReconciler) ensureIngressDeny(ctx context.Context, reader client.Reader, deny *netv1.NetworkPolicy) error {
	var current netv1.NetworkPolicy
	key := client.ObjectKeyFromObject(deny)
	if err := reader.Get(ctx, key, &current); client.IgnoreNotFound(err) != nil {
		return err
	} else if err != nil {
		if err := r.Create(ctx, deny); err != nil {
			return err
		}
	} else {
		if (current.Labels[security.RouteControlManagedByLabel] != security.RouteControlManagedByValue && current.Labels[security.RouteControlManagedByLabel] != catalog.Owner) || len(current.OwnerReferences) != 0 || current.Annotations["meta.helm.sh/release-name"] != "" || !current.DeletionTimestamp.IsZero() {
			return fmt.Errorf("unexpected owner or terminating namespace ingress policy %s", key)
		}
		if !apiequality.Semantic.DeepEqual(current.Spec, deny.Spec) || current.Labels[security.RouteControlManagedByLabel] != catalog.Owner || current.Labels[catalog.PolicyClassLabel] != deny.Labels[catalog.PolicyClassLabel] {
			current.Labels[security.RouteControlManagedByLabel] = catalog.Owner
			current.Labels[catalog.PolicyClassLabel] = deny.Labels[catalog.PolicyClassLabel]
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
	return nil
}

func (r *NetworkPolicyReconciler) pruneLegacyIngress(ctx context.Context, reader client.Reader, ns *corev1.Namespace, scoped bool) error {
	namespace := ns.Name
	var live netv1.NetworkPolicyList
	if err := reader.List(ctx, &live, client.InNamespace(namespace)); err != nil {
		return err
	}
	if slices.ContainsFunc(live.Items, func(p netv1.NetworkPolicy) bool { return catalog.LegacyIngressName(p.Name) }) {
		// Older installations may have recorded specific legacy and replacement
		// UIDs during cutover. Honor that proof before deleting either side.
		if _, err := mesh.RetireTrafficGroupLegacyPolicies(ctx, r.Client, reader, ns, scoped); err != nil {
			return fmt.Errorf("%w: %w", errTrafficGroupCutover, err)
		}
	}
	for _, np := range live.Items {
		ownedLegacy := catalog.LegacyIngressName(np.Name) && !broadTrafficGroupIngress(np.Name) && np.Labels[security.RouteControlManagedByLabel] == "" && len(np.OwnerReferences) == 0 && np.Annotations["helm.sh/hook"] == "" && np.Annotations["meta.helm.sh/release-name"] == ""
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
