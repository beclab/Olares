package webhook

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Existing controllers keep namespace-scoped rights outside the handoff.
// Never grant the receiver cluster-wide Secret or NetworkPolicy writes.
func syncDependencies(ctx context.Context, c client.Client, uid types.UID, next map[string]access.Fence) error {
	var spaces core.NamespaceList
	if err := c.List(ctx, &spaces); err != nil {
		return err
	}
	if spaces.Continue != "" || spaces.ResourceVersion == "" {
		return fmt.Errorf("incomplete namespace inventory")
	}
	const credentials = "olares-application-credentials"
	wanted := map[string]map[string]bool{credentials: {}}
	for i := range spaces.Items {
		ns := &spaces.Items[i]
		n, l := ns.Name, ns.Labels
		if n == access.Namespace || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || security.IsPublicNamespace(n) {
			continue
		}
		shared := l[security.NamespaceSharedLabel]
		app := l[security.NamespaceOwnerLabel] != "" || shared != "" && shared != "false"
		if app && n != frameworkNS && n != "os-gateway" && n != "os-platform" {
			wanted[credentials][n] = true
		}

	}
	for role, names := range wanted {
		var bindings rbac.RoleBindingList
		if err := c.List(ctx, &bindings, client.MatchingFields{"metadata.name": role}); err != nil {
			return err
		}
		if bindings.Continue != "" || bindings.ResourceVersion == "" {
			return fmt.Errorf("incomplete binding inventory")
		}
		ref := rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role}
		subject := rbac.Subject{Kind: "ServiceAccount", Name: "app-service-runtime", Namespace: frameworkNS}
		for i := range bindings.Items {
			b := &bindings.Items[i]
			if b.Annotations[access.InstallationKey] != string(uid) || b.RoleRef != ref || len(b.Subjects) != 1 || b.Subjects[0] != subject || len(b.OwnerReferences) != 0 {
				return fmt.Errorf("foreign access binding %s/%s", b.Namespace, role)
			}
			if !names[b.Namespace] {
				if err := c.Delete(ctx, b, client.Preconditions{UID: &b.UID, ResourceVersion: &b.ResourceVersion}); err != nil {
					return err
				}
			}
			delete(names, b.Namespace)
		}
		for ns := range names {
			b := &rbac.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: role, Namespace: ns, Annotations: map[string]string{access.InstallationKey: string(uid)}}, RoleRef: ref, Subjects: []rbac.Subject{subject}}
			if err := c.Create(ctx, b); err != nil {
				return err
			}
		}
	}
	return nil
}
