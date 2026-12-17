package upgrade

import (
	"context"
	"fmt"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Validate both namespaces before upgrading either one. A retry can resume
// a partially pinned pair, but cannot transfer a release to another user.
func pinTenant(ctx context.Context, c client.Client, name string, uid types.UID, bfl *apps.StatefulSet) error {
	const pin = "access.olares.io/tenant-uid"
	var user unstructured.Unstructured
	user.SetGroupVersionKind(schema.GroupVersionKind{Group: "iam.kubesphere.io", Version: "v1alpha2", Kind: "User"})
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &user); err != nil {
		return err
	}
	if uid == "" || user.GetUID() != uid || user.GetDeletionTimestamp() != nil || bfl == nil || bfl.UID == "" || bfl.DeletionTimestamp != nil ||
		bfl.Name != "bfl" || bfl.Namespace != "user-space-"+name || bfl.Annotations["username"] != name ||
		bfl.Annotations["meta.helm.sh/release-name"] != "launcher-"+name || bfl.Annotations["meta.helm.sh/release-namespace"] != bfl.Namespace {
		return fmt.Errorf("unverified tenant launcher for %s", name)
	}
	var pending []*core.Namespace
	for _, scope := range []struct{ name, kind string }{{bfl.Namespace, "user-space"}, {"user-system-" + name, "user-internal"}} {
		var ns core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: scope.name}, &ns); err != nil {
			return err
		}
		l := ns.Labels
		if ns.UID == "" || ns.ResourceVersion == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
			l["bytetrade.io/ns-owner"] != name || l["bytetrade.io/ns-type"] != scope.kind || l[pin] != "" && l[pin] != string(uid) {
			return fmt.Errorf("tenant identity conflict in %s", scope.name)
		}
		if l[pin] == "" {
			pending = append(pending, &ns)
		}
	}
	for _, ns := range pending {
		before := ns.DeepCopy()
		ns.Labels[pin] = string(uid)
		if err := c.Patch(ctx, ns, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return err
		}
	}
	return nil
}
