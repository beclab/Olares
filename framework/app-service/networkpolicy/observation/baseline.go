// Package observation verifies the live policy objects before installation advances.
package observation

import (
	"context"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func Baseline(ctx context.Context, kube kubernetes.Interface) (string, error) {
	deploy, err := kube.AppsV1().Deployments("kube-system").Get(ctx, catalog.Owner, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "controller Deployment", nil
	}
	if err != nil {
		return "", err
	}
	if deploy.DeletionTimestamp != nil || deploy.Generation != deploy.Status.ObservedGeneration || deploy.Status.UpdatedReplicas != 1 || deploy.Status.ReadyReplicas != 1 {
		return "current controller replica", nil
	}
	namespaces, err := kube.CoreV1().Namespaces().List(ctx, meta.ListOptions{})
	if err != nil {
		return "", err
	}
	list, err := kube.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
	if err != nil {
		return "", err
	}
	byNamespace := make(map[string][]*netv1.NetworkPolicy)
	for i := range list.Items {
		p := &list.Items[i]
		byNamespace[p.Namespace] = append(byNamespace[p.Namespace], p)
	}
	for _, ns := range namespaces.Items {
		if ns.DeletionTimestamp != nil {
			continue
		}
		policies := make(map[string]*netv1.NetworkPolicy, len(byNamespace[ns.Name]))
		for _, p := range byNamespace[ns.Name] {
			if catalog.RetiredGPUIngress(p) {
				return ns.Name + "/" + p.Name + " to retire", nil
			}
			switch p.Labels[catalog.OwnerLabel] {
			case catalog.Owner, "app-service", "access-policy":
				if slices.Contains(p.Spec.PolicyTypes, netv1.PolicyTypeEgress) || len(p.Spec.Egress) > 0 || p.Labels["gateway.olares.io/transport-route"] != "" {
					return ns.Name + "/" + p.Name + " to retire before ingress-only installation", nil
				}
			}
			if catalog.SupersededMiddlewareIngress(p) != "" || (catalog.LegacyIngressName(p.Name) && len(p.Spec.Ingress) > 0) {
				return ns.Name + "/" + p.Name + " to retire", nil
			}
			policies[p.Name] = p
		}
		if ns.Name != catalog.GPUNamespace && !catalog.IsDeny(policies[catalog.NamespaceDenyIngress]) {
			return ns.Name + "/" + catalog.NamespaceDenyIngress, nil
		}
		expectedPolicies := append(catalog.Static(ns.Name), catalog.InternalIngress(&ns)...)
		middleware, err := catalog.MiddlewareIngress(ns.Name, func(name string) (*core.Service, error) {
			return kube.CoreV1().Services(ns.Name).Get(ctx, name, meta.GetOptions{})
		})
		if err != nil {
			return "", err
		}
		for _, expected := range append(expectedPolicies, middleware...) {
			if deploy.Spec.Template.Annotations[catalog.TenantProxyAnnotation] == "retired" {
				catalog.WithdrawTenantProxy(&expected)
			}
			p := policies[catalog.Prefix+expected.Name]
			if p == nil {
				return ns.Name + "/" + catalog.Prefix + expected.Name, nil
			}
			if p.DeletionTimestamp != nil || p.Labels[catalog.OwnerLabel] != catalog.Owner || !equality.Semantic.DeepEqual(expected.Spec, p.Spec) {
				return ns.Name + "/" + p.Name + " to converge", nil
			}
		}
	}
	return "", nil
}
