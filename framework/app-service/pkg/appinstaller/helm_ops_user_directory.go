package appinstaller

import (
	"context"
	"fmt"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	userDirectoryRole    = "backend:lldap-provider"
	userDirectoryManager = "bytetrade.io/user-directory-managed"
)

// PrepareAppPermissions supplies permissions needed by pods on first admission.
func (h *HelmOps) PrepareAppPermissions() error {
	if err := h.EnsureOlaresCLICredential(); err != nil {
		return err
	}
	if !h.app.UserDirectory {
		return nil
	}
	kube, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}
	return h.setUserDirectoryPermission(kube, true)
}

// UpgradeWithAppPermissions grants the permanent directory permission before
// Helm applies the new chart. Helm can then remove its old binding independently.
func (h *HelmOps) UpgradeWithAppPermissions(upgrade func() error) error {
	if err := h.EnsureOlaresCLICredential(); err != nil {
		return err
	}
	kube, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}
	return h.upgradeWithUserDirectoryPermission(kube, upgrade)
}

func (h *HelmOps) upgradeWithUserDirectoryPermission(kube kubernetes.Interface, upgrade func() error) error {
	if !h.app.UserDirectory {
		if err := upgrade(); err != nil {
			return err
		}
		return h.setUserDirectoryPermission(kube, false)
	}
	if err := h.setUserDirectoryPermission(kube, true); err != nil {
		return err
	}
	// Helm can return an error after applying workloads that need this binding.
	return upgrade()
}

func (h *HelmOps) setUserDirectoryPermission(kube kubernetes.Interface, enabled bool) error {
	account := "default"
	if name := h.app.ServiceAccountName; name != nil && *name != "" {
		account = *name
	}
	if enabled {
		if len(validation.IsDNS1123Subdomain(account)) != 0 {
			return fmt.Errorf("invalid user directory service account %q", account)
		}
		if err := ensureNamespace(h.ctx, kube, h.app.Namespace); err != nil {
			return err
		}
	}
	return reconcileUserDirectoryBinding(h.ctx, kube, h.app.Namespace, h.app.AppName, account, enabled)
}

func reconcileUserDirectoryBinding(ctx context.Context, kube kubernetes.Interface, namespace, app, account string, enabled bool) error {
	bindings := kube.RbacV1().ClusterRoleBindings()
	// Application namespaces are unique across the cluster. The suffix is
	// reserved for app-service so it can coexist with a chart-owned binding.
	name := namespace + ":lldap-provider"
	subjects := []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: namespace, Name: account}}
	role := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: userDirectoryRole}

	return retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		current, err := bindings.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			if !enabled {
				return nil
			}
			_, err = bindings.Create(ctx, &rbacv1.ClusterRoleBinding{
				ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: map[string]string{userDirectoryManager: app}},
				RoleRef:    role,
				Subjects:   subjects,
			}, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if app == "" || current.Annotations[userDirectoryManager] != app || current.Annotations["meta.helm.sh/release-name"] != "" {
			if enabled {
				return fmt.Errorf("user directory ClusterRoleBinding %s belongs to a different deployment", name)
			}
			return nil
		}
		if current.RoleRef != role {
			return fmt.Errorf("user directory ClusterRoleBinding %s has an unexpected role", name)
		}
		if !enabled {
			uid, version := current.UID, current.ResourceVersion
			err := bindings.Delete(ctx, name, metav1.DeleteOptions{
				Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version},
			})
			if apierrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		if slices.Equal(current.Subjects, subjects) {
			return nil
		}
		current.Subjects = subjects
		_, err = bindings.Update(ctx, current, metav1.UpdateOptions{})
		return err
	})
}
