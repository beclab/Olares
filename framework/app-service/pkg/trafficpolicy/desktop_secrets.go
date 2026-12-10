package trafficpolicy

import (
	"context"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const desktopUserUID = "traffic.olares.io/user-uid"

var desktopUsers = schema.GroupVersionResource{Group: "iam.kubesphere.io", Version: "v1alpha2", Resource: "users"}

// The privileged Helm enrollment pins both the source namespace and the User
// incarnation. The desktop can be unready here: it needs this grant to start.
func (r *releaseMeshReconciler) desktopSecretsBound(ctx context.Context, b *rbac.RoleBinding, space, tenant string) (bool, error) {
	uid := b.Annotations[desktopUserUID]
	if uid == "" || b.Namespace != "os-protected" || space != "user-space-"+tenant {
		return false, nil
	}
	user, err := r.api.Resource(desktopUsers).Get(ctx, tenant, meta.GetOptions{})
	if err != nil {
		return false, client.IgnoreNotFound(err)
	}
	state, _, err := unstructured.NestedString(user.Object, "status", "state")
	if err != nil || string(user.GetUID()) != uid || user.GetDeletionTimestamp() != nil || (state != "Creating" && state != "Created" && state != "Active") {
		return false, err
	}
	var desktop apps.Deployment
	var account core.ServiceAccount
	if err := r.reader.Get(ctx, client.ObjectKey{Namespace: space, Name: "olares-app-deployment"}, &desktop); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	if err := r.reader.Get(ctx, client.ObjectKey{Namespace: space, Name: "system-frontend"}, &account); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	for _, obj := range []client.Object{&desktop, &account} {
		release := obj.GetAnnotations()["meta.helm.sh/release-name"]
		if obj.GetUID() == "" || obj.GetDeletionTimestamp() != nil || obj.GetLabels()[catalog.OwnerLabel] != "Helm" || obj.GetAnnotations()["meta.helm.sh/release-namespace"] != space || (release != "system-apps" && release != "system-apps-"+tenant) {
			return false, nil
		}
	}
	pod := desktop.Spec.Template
	return desktop.Annotations["meta.helm.sh/release-name"] == account.Annotations["meta.helm.sh/release-name"] && pod.Labels["app"] == "olares-app" && pod.Spec.ServiceAccountName == account.Name &&
		slices.ContainsFunc(pod.Spec.Containers, func(c core.Container) bool { return c.Name == "user-service" }), nil
}

// Migrate only explicit settings paths that the installed provider contract
// currently grants to this frontend. A missing verb, path or binding withdraws access.
func (r *releaseMeshReconciler) desktopSecretsAccess(ctx context.Context, space, tenant string) ([]unstructured.Unstructured, error) {
	name := tenant + ":secret-settings-provider-svc"
	var role rbac.ClusterRole
	var binding rbac.ClusterRoleBinding
	if err := r.reader.Get(ctx, client.ObjectKey{Name: "backend:" + name}, &binding); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	subject := rbac.Subject{Kind: "ServiceAccount", Namespace: space, Name: "system-frontend"}
	if binding.DeletionTimestamp != nil || binding.RoleRef != (rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: name}) || !slices.Contains(binding.Subjects, subject) {
		return nil, nil
	}
	if err := r.reader.Get(ctx, client.ObjectKey{Name: name}, &role); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	if role.DeletionTimestamp != nil || role.Annotations["provider-registry-ref"] != "user-system-"+tenant+"/secret" || role.Annotations["provider-service-ref"] != "infisical-service.os-protected:8080" {
		return nil, nil
	}
	return frameworkmesh.DesktopSecretsGrant(tenant, func(path string) bool {
		return slices.ContainsFunc(role.Rules, func(rule rbac.PolicyRule) bool {
			return (slices.Contains(rule.Verbs, "*") || slices.Contains(rule.Verbs, "post")) && slices.Contains(rule.NonResourceURLs, path+"?workspace=settings")
		})
	}), nil
}
