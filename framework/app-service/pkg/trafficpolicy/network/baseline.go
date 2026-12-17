package network

import (
	"context"
	"fmt"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

// WaitForApplication reads the live baseline before Helm starts any pods.
// Owner labels may require a workload first. In that case only an exclusive,
// namespace-wide deny can break the cycle, never an old or mixed grant set.
func WaitForApplication(ctx context.Context, k kubernetes.Interface, ns *core.Namespace) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	control, err := k.CoreV1().Namespaces().Get(ctx, ControlNamespace, meta.GetOptions{})
	if err != nil {
		return err
	}
	if control.UID == "" || control.DeletionTimestamp != nil {
		return fmt.Errorf("invalid network installation")
	}
	catalog, err := releaseCatalog()
	if err != nil {
		return err
	}
	err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		live, err := k.CoreV1().Namespaces().Get(ctx, ns.Name, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		if live.UID != ns.UID || !managed(live) || live.Labels[constants.ApplicationNameLabel] != ns.Labels[constants.ApplicationNameLabel] ||
			live.Labels[constants.ApplicationInstallUserLabel] != ns.Labels[constants.ApplicationInstallUserLabel] {
			return false, fmt.Errorf("application namespace changed")
		}
		list, err := k.NetworkingV1().NetworkPolicies(ns.Name).List(ctx, meta.ListOptions{})
		if err != nil {
			return false, err
		}
		if list.ResourceVersion == "" || list.Continue != "" || len(list.Items) == 0 {
			return false, nil
		}
		for i := range list.Items {
			p := &list.Items[i]
			if p.DeletionTimestamp != nil || p.UID == "" || p.ResourceVersion == "" || p.Labels[ManagedBy] != Executor || p.Labels[ScopeLabel] != string(ns.UID) ||
				p.Annotations[InstallationKey] != string(control.UID) || p.Annotations[TemplateKey] != catalog.Digest {
				return false, nil
			}
		}
		p := &list.Items[0]
		if len(list.Items) == 1 && p.Name == "others-np" && ingressOnly(p.Spec) && len(p.Spec.Ingress) == 0 && len(p.Spec.PodSelector.MatchLabels)+len(p.Spec.PodSelector.MatchExpressions) == 0 {
			return true, nil
		}
		cm, err := k.CoreV1().ConfigMaps(ControlNamespace).Get(ctx, Receipt, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		return cm.DeletionTimestamp == nil && cm.Data["installation"] == string(control.UID) && cm.Data["revision"] != "" && cm.Data["revision"] == cm.Annotations["revision"] &&
			cm.Data["ns."+ns.Name] == string(ns.UID) && cm.Data["policies."+ns.Name] == policyRefs(ns.Name, list.Items), nil
	})
	if err != nil {
		return fmt.Errorf("waiting for application network in %s: %w", ns.Name, err)
	}
	return nil
}
