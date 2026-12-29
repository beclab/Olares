package network

import (
	"context"
	"fmt"
	"strings"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// RetireWizard closes the registered NodePort before deleting its workload.
// The service pin survives an interrupted cleanup. The normal takeover sweep
// removes the deployment's mesh rules after its UID is gone.
func RetireWizard(ctx context.Context, k kubernetes.Interface, target Binding, installation, owner types.UID) (bool, error) {
	if !target.verified() || target.Namespace.Name != "user-space-"+target.Owner || installation == "" || owner == "" || target.Namespace.Annotations["access.olares.io/network-installation"] != string(installation) {
		return false, fmt.Errorf("invalid wizard retirement scope")
	}
	ns := target.Namespace.Name
	services := k.CoreV1().Services(ns)
	svc, err := services.Get(ctx, "wizard", meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	pin := svc.Annotations[wizardPin]
	if pin == "" {
		return false, nil
	}
	parts := strings.SplitN(pin, "/", 7)
	if len(parts) != 7 || !wizardRelease(svc, ns) || !wizardListener(svc) || svc.ResourceVersion == "" ||
		parts[0] != string(installation) || parts[1] != string(target.UID) || parts[2] != string(owner) ||
		parts[3] != string(svc.UID) || parts[4] == "" || parts[5] == "" || parts[6] == "" {
		return false, fmt.Errorf("changed wizard service")
	}
	switch svc.Spec.Type {
	case core.ServiceTypeNodePort:
		if svc.Spec.Ports[0].NodePort != 30180 {
			return false, fmt.Errorf("unexpected wizard port")
		}
		svc.Spec.Type = core.ServiceTypeClusterIP
		svc.Spec.ExternalTrafficPolicy = ""
		svc.Spec.Ports[0].NodePort = 0
		if _, err = services.Update(ctx, svc, meta.UpdateOptions{}); err != nil {
			return false, err
		}
	case core.ServiceTypeClusterIP:
	default:
		return false, fmt.Errorf("unexpected wizard service type")
	}
	deps := k.AppsV1().Deployments(ns)
	dep, err := deps.Get(ctx, "wizard", meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !wizardRelease(dep, ns) || string(dep.UID) != parts[4] || dep.ResourceVersion == "" ||
		dep.Spec.Template.Spec.ServiceAccountName != "bfl-wizard" || dep.Spec.Template.Labels["app"] != "wizard" {
		return false, fmt.Errorf("changed wizard deployment")
	}
	sa, err := k.CoreV1().ServiceAccounts(ns).Get(ctx, "bfl-wizard", meta.GetOptions{})
	if err != nil {
		return false, err
	}
	if !wizardRelease(sa, ns) || string(sa.UID) != parts[5] {
		return false, fmt.Errorf("changed wizard account")
	}
	err = deps.Delete(ctx, dep.Name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &dep.UID, ResourceVersion: &dep.ResourceVersion}})
	return true, err
}
