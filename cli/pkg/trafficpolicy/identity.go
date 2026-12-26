package trafficpolicy

import (
	"context"
	"fmt"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

const bootstrapOwner = "access.olares.io/controller-owner"

// Installation identities must exist before Helm can pin their UIDs in the
// admission policies. Keep these objects across retries and release upgrades.
func bootstrap(ctx context.Context, k kubernetes.Interface) (*core.Namespace, *core.ServiceAccount, error) {
	namespaces := k.CoreV1().Namespaces()
	ns, err := namespaces.Get(ctx, Namespace, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		ns, err = namespaces.Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: Namespace,
			Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted", "access.olares.io/managed": "true"},
			// Existing installations keep their choice, including an absent mode.
			Annotations: map[string]string{bootstrapOwner: Name, "access.olares.io/approval-mode": "automatic"}}}, meta.CreateOptions{})
	}
	if err != nil {
		return nil, nil, err
	}
	if !ownedIdentity(ns) || ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" || ns.Labels["access.olares.io/managed"] != "true" {
		return nil, nil, fmt.Errorf("foreign installation namespace %s", Namespace)
	}
	accounts := k.CoreV1().ServiceAccounts(Namespace)
	a, err := accounts.Get(ctx, Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		a, err = accounts.Create(ctx, &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: Name, Namespace: Namespace,
			Annotations: map[string]string{bootstrapOwner: Name, installation: string(ns.UID)}}, AutomountServiceAccountToken: ptr.To(false)}, meta.CreateOptions{})
	}
	if err != nil {
		return nil, nil, err
	}
	if !ownedIdentity(a) || a.AutomountServiceAccountToken == nil || *a.AutomountServiceAccountToken ||
		a.Annotations[installation] != string(ns.UID) {
		return nil, nil, fmt.Errorf("foreign installation account %s", Name)
	}
	return ns, a, nil
}

func ownedIdentity(obj meta.Object) bool {
	if obj.GetUID() == "" || obj.GetDeletionTimestamp() != nil {
		return false
	}
	a := obj.GetAnnotations()
	return a[bootstrapOwner] == Name && a["meta.helm.sh/release-name"] == "" && a["meta.helm.sh/release-namespace"] == ""
}
