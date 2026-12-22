package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Objects the removed fileserver reconciler created so l4 could route Files
// requests per node. Files now forwards between nodes itself and l4 no longer
// routes Files, so these are leftovers. A leftover ClusterRole is harmful:
// its provider-service-ref is an old Files pod IP, which another pod may
// reuse.
const (
	// fileServerNodeServiceAnnotation marked the per-node files-<node>
	// Services in user-system-<user>.
	fileServerNodeServiceAnnotation = "olare/files-node-server"
	legacyFilesRoleInfix            = ":files-frontend-domain-"
	providerRegistryRefAnnotation   = "provider-registry-ref"
)

// CleanupLegacyFileserverObjects deletes what the old fileserver reconciler
// owned and nothing else:
//   - Services named files-* in user-system-* namespaces annotated
//     olare/files-node-server=true;
//   - ClusterRoles <user>:files-frontend-domain-<x> whose
//     provider-registry-ref starts with user-system-<user>/files- (the
//     settings and share roles, and files-frontend-domain itself, point
//     elsewhere and are kept);
//   - the ClusterRoleBinding user:<role> bound to each such role.
//
// It is idempotent. Failures are logged and returned joined; callers should
// not treat them as fatal.
func CleanupLegacyFileserverObjects(ctx context.Context, reader client.Reader, writer client.Writer) error {
	var errs []error

	var svcs corev1.ServiceList
	if err := reader.List(ctx, &svcs); err != nil {
		errs = append(errs, fmt.Errorf("list services: %w", err))
	} else {
		for i := range svcs.Items {
			svc := &svcs.Items[i]
			if !strings.HasPrefix(svc.Namespace, "user-system-") ||
				!strings.HasPrefix(svc.Name, "files-") ||
				svc.Annotations[fileServerNodeServiceAnnotation] != "true" {
				continue
			}
			klog.Infof("legacy-fileserver-cleanup: deleting service %s/%s", svc.Namespace, svc.Name)
			if err := writer.Delete(ctx, svc); err != nil && !apierrors.IsNotFound(err) {
				errs = append(errs, fmt.Errorf("delete service %s/%s: %w", svc.Namespace, svc.Name, err))
			}
		}
	}

	var roles rbacv1.ClusterRoleList
	if err := reader.List(ctx, &roles); err != nil {
		errs = append(errs, fmt.Errorf("list cluster roles: %w", err))
		return logCleanupErrors(errs)
	}
	var stale []*rbacv1.ClusterRole
	staleNames := map[string]bool{}
	for i := range roles.Items {
		role := &roles.Items[i]
		if isLegacyFileserverRole(role) {
			stale = append(stale, role)
			staleNames[role.Name] = true
		}
	}
	if len(stale) == 0 {
		return logCleanupErrors(errs)
	}

	// Bindings first, so no binding is left pointing at a deleted role.
	var bindings rbacv1.ClusterRoleBindingList
	if err := reader.List(ctx, &bindings); err != nil {
		errs = append(errs, fmt.Errorf("list cluster role bindings: %w", err))
	} else {
		for i := range bindings.Items {
			b := &bindings.Items[i]
			roleName := strings.TrimPrefix(b.Name, "user:")
			if roleName == b.Name || !staleNames[roleName] || b.RoleRef.Kind != "ClusterRole" || b.RoleRef.Name != roleName {
				continue
			}
			klog.Infof("legacy-fileserver-cleanup: deleting cluster role binding %s", b.Name)
			if err := writer.Delete(ctx, b); err != nil && !apierrors.IsNotFound(err) {
				errs = append(errs, fmt.Errorf("delete cluster role binding %s: %w", b.Name, err))
			}
		}
	}

	for _, role := range stale {
		klog.Infof("legacy-fileserver-cleanup: deleting cluster role %s (%s=%s)", role.Name,
			providerRegistryRefAnnotation, role.Annotations[providerRegistryRefAnnotation])
		if err := writer.Delete(ctx, role); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("delete cluster role %s: %w", role.Name, err))
		}
	}
	return logCleanupErrors(errs)
}

// isLegacyFileserverRole reports whether role is a per-node
// <user>:files-frontend-domain-<x> role made by the old reconciler, which
// always pointed provider-registry-ref at user-system-<user>/files-<node>.
func isLegacyFileserverRole(role *rbacv1.ClusterRole) bool {
	user, suffix, ok := strings.Cut(role.Name, legacyFilesRoleInfix)
	if !ok || user == "" || suffix == "" || strings.Contains(user, ":") {
		return false
	}
	return strings.HasPrefix(role.Annotations[providerRegistryRefAnnotation],
		fmt.Sprintf("user-system-%s/files-", user))
}

func logCleanupErrors(errs []error) error {
	for _, err := range errs {
		klog.Errorf("legacy-fileserver-cleanup: %v", err)
	}
	return errors.Join(errs...)
}
