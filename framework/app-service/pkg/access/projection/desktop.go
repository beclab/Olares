package projection

import (
	"context"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const DesktopReadPath = "/app-service/v1/systemenvs"
const BFLPrefix = "/app-service/v1/tenant/"
const BFLListPath = BFLPrefix + "apps"

// TenantActive binds an owner to the enrolled namespace and current user.
// Never use an HTTP claim as the owner of a caller's workload.
func TenantActive(ctx context.Context, reader client.Reader, pin types.UID, owner string) bool {
	if reader == nil || pin == "" || len(validation.IsDNS1123Label(owner)) != 0 || len(validation.IsDNS1123Label("user-space-"+owner)) != 0 {
		return false
	}
	var control, ns core.Namespace
	var user iam.User
	key := client.ObjectKey{Name: "user-space-" + owner}
	if reader.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control) != nil {
		return false
	}
	var binding core.ConfigMap
	if control.UID != pin || control.DeletionTimestamp != nil ||
		reader.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: "entry-" + key.Name}, &binding) != nil ||
		binding.DeletionTimestamp != nil || binding.Annotations[access.Group+"/network-installation"] != string(pin) ||
		reader.Get(ctx, key, &ns) != nil || ns.UID == "" || string(ns.UID) != binding.Annotations[access.Group+"/namespace-uid"] ||
		ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
		ns.Labels[security.NamespaceTypeLabel] != security.UserSpace || ns.Labels[security.NamespaceOwnerLabel] != owner ||
		reader.Get(ctx, client.ObjectKey{Name: owner}, &user) != nil || user.Name != owner || user.UID == "" || user.DeletionTimestamp != nil {
		return false
	}
	return string(user.UID) == binding.Annotations[access.Group+"/owner-uid"]
}

func DesktopOwner(ctx context.Context, reader client.Reader, pin types.UID, peer string) string {
	return systemOwner(ctx, reader, pin, peer, "system-frontend", "olares-app")
}

func BFLOwner(ctx context.Context, reader client.Reader, pin types.UID, peer string) string {
	return systemOwner(ctx, reader, pin, peer, "bytetrade-controller", "bfl")
}

// Linkerd enforces the route. Resolve only the tenant behind the authenticated
// peer and check that the installed application still owns that workload.
func systemOwner(ctx context.Context, reader client.Reader, pin types.UID, peer, account, application string) string {
	const suffix = ".serviceaccount.identity.os-mesh.cluster.local"
	owner := strings.TrimSuffix(strings.TrimPrefix(peer, account+".user-space-"), suffix)
	ns := "user-space-" + owner
	if peer != account+"."+ns+suffix || !TenantActive(ctx, reader, pin, owner) {
		return ""
	}
	var sa core.ServiceAccount
	if reader.Get(ctx, client.ObjectKey{Namespace: ns, Name: account}, &sa) != nil || sa.UID == "" || sa.DeletionTimestamp != nil {
		return ""
	}
	var desktop apps.Deployment
	var launcher apps.StatefulSet
	var workload client.Object = &desktop
	template, name := &desktop.Spec.Template, "olares-app-deployment"
	if application == "bfl" {
		workload, template, name = &launcher, &launcher.Spec.Template, "bfl"
	}
	if reader.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, workload) != nil ||
		workload.GetUID() == "" || workload.GetDeletionTimestamp() != nil {
		return ""
	}
	if template.Spec.HostNetwork || template.Spec.ServiceAccountName != account || template.Annotations["linkerd.io/inject"] != "enabled" {
		return ""
	}
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
	err := reader.Get(ctx, client.ObjectKey{Name: appapi.AppResourceName(application, ns)}, app)
	if apierrors.IsNotFound(err) && application == "bfl" && access.LauncherOwned(launcher.ObjectMeta, owner) {
		return owner
	}
	if err != nil || app.GetUID() == "" || app.GetDeletionTimestamp() != nil ||
		app.GetAnnotations()[access.AccountKey] != string(sa.UID) || app.GetAnnotations()[access.WorkloadKey] != string(workload.GetUID()) {
		return ""
	}
	spec, _ := app.Object["spec"].(map[string]any)
	if spec["isSysApp"] != true || spec["owner"] != owner || spec["name"] != application || spec["namespace"] != ns || spec["deployment"] != name {
		return ""
	}
	return owner
}
