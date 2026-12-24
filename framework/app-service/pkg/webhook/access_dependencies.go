package webhook

import (
	"context"
	"fmt"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Existing controllers keep namespace-scoped rights outside the handoff.
// Never grant the receiver cluster-wide Secret or NetworkPolicy writes.
func syncDependencies(ctx context.Context, c client.Client, uid types.UID) error {
	return syncDependencyBindings(ctx, c, uid, nil)
}

// The fast path reuses the authoritative installer checks, but can only
// bootstrap missing receiver bindings for the observed namespace UIDs.
// Retirement and pruning belong to the complete inventory pass.
func syncDependencyBindings(ctx context.Context, c client.Client, uid types.UID, targets routecontrol.PendingReceivers) error {
	var spaces core.NamespaceList
	if err := c.List(ctx, &spaces); err != nil {
		return err
	}
	if spaces.Continue != "" || spaces.ResourceVersion == "" {
		return fmt.Errorf("incomplete namespace inventory")
	}
	const credentials = "olares-application-credentials"
	const revisions = "olares-application-releases"
	const inputs = "olares-tenant-inputs"
	const router = "olares-router-installer"
	const receiver = "olares-shared-receiver"
	var managers appv1.ApplicationManagerList
	if err := c.List(ctx, &managers); err != nil {
		return err
	}
	if managers.Continue != "" || managers.ResourceVersion == "" {
		return fmt.Errorf("incomplete manager inventory")
	}
	index := network.BuildIndex(nil, managers.Items, nil, nil)
	// Validate issuer-owned namespaces for the launcher's Helm history.
	// The UID keeps a replacement user from inheriting a previous installation.
	users := map[string]types.UID{}
	deleting := map[string]types.UID{}
	var tenants iam.UserList
	if err := c.List(ctx, &tenants); err != nil {
		return err
	}
	if tenants.Continue != "" || tenants.ResourceVersion == "" {
		return fmt.Errorf("incomplete user inventory")
	}
	for i := range tenants.Items {
		u := &tenants.Items[i]
		if u.DeletionTimestamp == nil {
			users[u.Name] = u.UID
		} else if slices.Contains(u.Finalizers, security.UserFinalizer) {
			deleting[u.Name] = u.UID
		}
	}
	wanted := map[string]map[string]bool{credentials: {}, revisions: {}, inputs: {}, router: {}, receiver: {}}
	for i := range spaces.Items {
		ns := &spaces.Items[i]
		n, l := ns.Name, ns.Labels
		if targets != nil && (targets[n] == "" || targets[n] != ns.UID) {
			continue
		}
		if n == access.Namespace || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || security.IsPublicNamespace(n) {
			continue
		}
		owner := l[security.NamespaceOwnerLabel]
		if tenantUID := l[security.TenantUID]; tenantUID != "" {
			// Helm still needs its namespaced history during uninstall.
			// No other tenant credentials survive the deletion request.
			if owner != "" && tenantUID == string(deleting[owner]) && n == "user-space-"+owner && l[security.NamespaceTypeLabel] == security.UserSpace {
				wanted[revisions][n] = true
				continue
			}
			if owner == "" || users[owner] == "" || tenantUID != string(users[owner]) {
				// A deleted or replaced tenant must also lose the fallback credential grant.
				continue
			}
			switch {
			case n == "user-space-"+owner && l[security.NamespaceTypeLabel] == security.UserSpace:
				wanted[revisions][n] = true
				continue
			case n == "user-system-"+owner && l[security.NamespaceTypeLabel] == security.Internal:
				wanted[inputs][n] = true
				continue
			}
		}
		if index.HelmNamespace(ns) {
			if l[security.NamespaceSharedLabel] == "true" && l[constants.AppSharedLabel] != constants.AppSharedTrue && users[l[constants.ApplicationInstallUserLabel]] != "" {
				wanted[receiver][n] = true
			}
			if n == "router-shared" && l[constants.ApplicationNameLabel] == "router" && l[constants.AppSharedLabel] == constants.AppSharedTrue && users[l[constants.ApplicationInstallUserLabel]] != "" {
				wanted[router][n] = true
			}
			wanted[revisions][n] = true
			continue
		}
		shared := l[security.NamespaceSharedLabel]
		app := l[security.NamespaceOwnerLabel] != "" || shared == "true"
		if app && n != frameworkNS && n != "os-gateway" && n != "os-platform" {
			wanted[credentials][n] = true
		}
	}
	for role, names := range wanted {
		if targets != nil && (role != receiver || len(names) == 0) {
			continue
		}
		var bindings rbac.RoleBindingList
		if err := c.List(ctx, &bindings, client.MatchingFields{"metadata.name": role}); err != nil {
			// A rolling settings upgrade may not have installed this optional
			// role yet. Keep independent handoffs running without granting access.
			if role == receiver && apierrors.IsForbidden(err) {
				klog.ErrorS(err, "Waiting for shared receiver RBAC")
				continue
			}
			return err
		}
		if bindings.Continue != "" || bindings.ResourceVersion == "" {
			return fmt.Errorf("incomplete binding inventory")
		}
		ref := rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role}
		subject := rbac.Subject{Kind: "ServiceAccount", Name: access.AppServiceAccount, Namespace: frameworkNS}
		if role == receiver {
			subject.Name = "app-admission"
		}
		for i := range bindings.Items {
			b := &bindings.Items[i]
			if targets != nil && !names[b.Namespace] {
				continue
			}
			if b.Annotations[access.InstallationKey] != string(uid) || b.RoleRef != ref || len(b.Subjects) != 1 || b.Subjects[0] != subject || len(b.OwnerReferences) != 0 {
				return fmt.Errorf("foreign access binding %s/%s", b.Namespace, role)
			}
			if role == receiver && targets == nil {
				if err := routecontrol.PruneSharedGrants(ctx, c, b.Namespace, uid, names[b.Namespace]); err != nil {
					klog.ErrorS(err, "Shared grant cleanup pending", "namespace", b.Namespace)
					// Keep the receiver's cleanup permission until the sweep
					// succeeds. Never transfer it to the route writer.
					delete(names, b.Namespace)
					continue
				}
			}
			if !names[b.Namespace] {
				if err := c.Delete(ctx, b, client.Preconditions{UID: &b.UID, ResourceVersion: &b.ResourceVersion}); err != nil && !apierrors.IsNotFound(err) {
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
