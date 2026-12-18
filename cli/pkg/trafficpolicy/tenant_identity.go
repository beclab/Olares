package trafficpolicy

import (
	"context"
	"fmt"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const tenantUID = "access.olares.io/tenant-uid"

// The initial account and namespaces predate app-service. Only adopt the
// installer's account and settings releases, before any user workloads run.
func BindFirstTenant(ctx context.Context, c client.Client, name string) error {
	return bindTenant(ctx, c, name, "", true)
}

func BindUpgradeTenant(ctx context.Context, c client.Client, name string, uid types.UID, bfl *apps.StatefulSet) error {
	if uid == "" || bfl == nil || bfl.UID == "" || bfl.DeletionTimestamp != nil ||
		bfl.Name != "bfl" || bfl.Namespace != "user-space-"+name || bfl.Annotations["username"] != name ||
		bfl.Annotations["meta.helm.sh/release-name"] != "launcher-"+name || bfl.Annotations["meta.helm.sh/release-namespace"] != bfl.Namespace {
		return fmt.Errorf("unverified tenant launcher for %s", name)
	}
	return bindTenant(ctx, c, name, uid, false)
}

// Validate both namespaces before patching either. A retry can resume
// a partially pinned pair, but cannot transfer a release to another user.
func bindTenant(ctx context.Context, c client.Client, name string, uid types.UID, initial bool) error {
	if len(validation.IsDNS1123Label(name)) != 0 || len(validation.IsDNS1123Label("user-system-"+name)) != 0 {
		return fmt.Errorf("invalid tenant name")
	}
	var user unstructured.Unstructured
	user.SetGroupVersionKind(schema.GroupVersionKind{Group: "iam.kubesphere.io", Version: "v1alpha2", Kind: "User"})
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &user); err != nil {
		return err
	}
	if initial {
		a := user.GetAnnotations()
		if a["meta.helm.sh/release-name"] != "account" || a["meta.helm.sh/release-namespace"] != "default" || a["bytetrade.io/owner-role"] != "owner" {
			return fmt.Errorf("unverified installer account for %s", name)
		}
		uid = user.GetUID()
	}
	if uid == "" || user.GetUID() != uid || user.GetDeletionTimestamp() != nil {
		return fmt.Errorf("unverified tenant identity for %s", name)
	}
	var pending []*core.Namespace
	for _, scope := range []struct{ name, kind string }{{"user-space-" + name, "user-space"}, {"user-system-" + name, "user-internal"}} {
		var ns core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: scope.name}, &ns); err != nil {
			return err
		}
		l := ns.Labels
		if initial && (ns.Annotations["meta.helm.sh/release-name"] != "settings" || ns.Annotations["meta.helm.sh/release-namespace"] != "default" || ns.Annotations["kubesphere.io/creator"] != name) {
			return fmt.Errorf("unverified settings namespace %s", scope.name)
		}
		if ns.UID == "" || ns.ResourceVersion == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
			l["bytetrade.io/ns-owner"] != name || l["bytetrade.io/ns-type"] != scope.kind || l[tenantUID] != "" && l[tenantUID] != string(uid) {
			return fmt.Errorf("tenant identity conflict in %s", scope.name)
		}
		if l[tenantUID] == "" {
			pending = append(pending, &ns)
		}
	}
	for _, ns := range pending {
		before := ns.DeepCopy()
		ns.Labels[tenantUID] = string(uid)
		if err := c.Patch(ctx, ns, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return err
		}
	}
	return nil
}
