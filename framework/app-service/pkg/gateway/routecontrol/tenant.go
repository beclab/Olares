package routecontrol

import (
	"context"
	"maps"

	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// BindTenant provisions the same narrowly scoped access as the installer.
// Cross-namespace objects are collected with the original Namespace UID.
func BindTenant(ctx context.Context, c client.Client, ns *core.Namespace, owner, installation types.UID) error {
	if ns.UID == "" || owner == "" || installation == "" || ns.DeletionTimestamp != nil || ns.Name != "user-space-"+ns.Labels[NamespaceOwnerLabel] {
		return errPrivateRelease
	}
	if err := mesh.BindRelease(ctx, c, ns, "", ns.Labels[NamespaceOwnerLabel]); err != nil {
		return err
	}
	pins := map[string]string{installationKey: string(installation), ownerPin: string(owner), namespacePin: string(ns.UID)}
	ref := meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}
	id := func(space, name string) meta.ObjectMeta {
		return meta.ObjectMeta{Namespace: space, Name: name, Annotations: maps.Clone(pins), OwnerReferences: []meta.OwnerReference{ref}}
	}
	for _, name := range []string{"olares-network-writer", "olares-mesh-observer", "olares-shared-listener"} {
		if err := bindPrivateRole(ctx, c, id(ns.Name, name), nil); err != nil {
			return err
		}
	}
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	grant.SetName("entry-auth-" + ns.Name)
	grant.SetNamespace(authNamespace)
	grant.SetAnnotations(maps.Clone(pins))
	grant.SetOwnerReferences([]meta.OwnerReference{ref})
	grant.Object["spec"] = entryGrantSpec(ns.Name)
	if err := ensurePrivateObject(ctx, c, grant); err != nil {
		return err
	}
	receipt := "entry-" + ns.Name
	role := "olares-runtime-" + receipt
	if err := bindPrivateRole(ctx, c, id(authNamespace, role), []rbac.PolicyRule{{
		APIGroups: []string{gatewayGVK.Group}, Resources: []string{"referencegrants"}, ResourceNames: []string{grant.GetName()}, Verbs: []string{"get"},
	}}); err != nil {
		return err
	}
	if err := bindPrivateRole(ctx, c, id(entryControl, role), []rbac.PolicyRule{{
		APIGroups: []string{""}, Resources: []string{"configmaps"}, ResourceNames: []string{receipt}, Verbs: []string{"update"},
	}}); err != nil {
		return err
	}
	return ensurePrivateObject(ctx, c, &core.ConfigMap{ObjectMeta: id(entryControl, receipt)})
}
