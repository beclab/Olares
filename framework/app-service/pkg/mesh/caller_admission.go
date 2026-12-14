package mesh

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const callerLookup = "olares-admission-caller-secrets"

func reservedCallerNamespace(name string) bool {
	return security.IsUnderLayerNamespace(name) || strings.HasPrefix(name, "os-") || strings.HasPrefix(name, "kube-")
}

// The TLS mount guard denies a Pod if it cannot resolve the label of a
// referenced Secret. Grant get (never list/watch) only in caller namespaces.
func syncCallerLookup(ctx context.Context, c client.Client, ns *core.Namespace, enable bool) error {
	wanted := &rbac.RoleBinding{
		ObjectMeta: meta.ObjectMeta{Name: callerLookup, Namespace: ns.Name, OwnerReferences: []meta.OwnerReference{{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}}},
		RoleRef:    rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: callerLookup},
		Subjects:   []rbac.Subject{{Kind: "ServiceAccount", Namespace: "os-framework", Name: "app-admission"}},
	}
	live := &rbac.RoleBinding{}
	err := c.Get(ctx, client.ObjectKeyFromObject(wanted), live)
	if apierrors.IsNotFound(err) {
		if enable {
			return c.Create(ctx, wanted)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if live.DeletionTimestamp != nil || !reflect.DeepEqual(live.OwnerReferences, wanted.OwnerReferences) || live.RoleRef != wanted.RoleRef || !reflect.DeepEqual(live.Subjects, wanted.Subjects) {
		return fmt.Errorf("unexpected TLS lookup delegation in %s", ns.Name)
	}
	if !enable {
		return client.IgnoreNotFound(c.Delete(ctx, live, client.Preconditions{UID: &live.UID, ResourceVersion: &live.ResourceVersion}))
	}
	return nil
}
