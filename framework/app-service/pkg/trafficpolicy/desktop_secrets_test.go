package trafficpolicy

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestDesktopSecretsEnrollmentLifecycle(t *testing.T) {
	ctx := t.Context()
	r, b, store := tenantMeshFixture(t, "infisical", "os-protected")
	r.direct = true
	const space = "user-space-alice"
	var ns core.Namespace
	require.NoError(t, store.Get(ctx, client.ObjectKey{Name: space}, &ns))
	ns.Labels = map[string]string{security.NamespaceOwnerLabel: "alice", security.NamespaceTypeLabel: security.UserSpace}
	require.NoError(t, store.Update(ctx, &ns))
	b.Annotations[desktopUserUID] = "first-alice"
	require.NoError(t, store.Update(ctx, b))
	user := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "iam.kubesphere.io/v1alpha2", "kind": "User", "metadata": map[string]any{"name": "alice", "uid": "first-alice"}, "status": map[string]any{"state": "Creating"}}}
	users := r.api.Resource(desktopUsers)
	_, err := users.Create(ctx, user, meta.CreateOptions{})
	require.NoError(t, err)
	workload := meta.ObjectMeta{Namespace: space, Name: "olares-app-deployment", UID: "desktop", Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": "system-apps", "meta.helm.sh/release-namespace": space}}
	d := &apps.Deployment{ObjectMeta: workload, Spec: apps.DeploymentSpec{Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: map[string]string{"app": "olares-app"}}, Spec: core.PodSpec{ServiceAccountName: "system-frontend", Containers: []core.Container{{Name: "user-service"}}}}}}
	require.NoError(t, store.Create(ctx, d))
	workload.Name = "system-frontend"
	workload.UID = "desktop-sa"
	sa := &core.ServiceAccount{ObjectMeta: workload}
	require.NoError(t, store.Create(ctx, sa))
	const roleName = "alice:secret-settings-provider-svc"
	role := &rbac.ClusterRole{ObjectMeta: meta.ObjectMeta{Name: roleName, Annotations: map[string]string{"provider-registry-ref": "user-system-alice/secret", "provider-service-ref": "infisical-service.os-protected:8080"}}, Rules: []rbac.PolicyRule{{Verbs: []string{"*"}, NonResourceURLs: []string{"/ListSecret?workspace=settings", "/CreateSecret?workspace=settings", "/RetrieveSecret?workspace=dashboard", "/*"}}}}
	link := &rbac.ClusterRoleBinding{ObjectMeta: meta.ObjectMeta{Name: "backend:" + roleName}, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: roleName}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: sa.Name, Namespace: space}}}
	require.NoError(t, store.Create(ctx, role))
	reconcile := func() {
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)})
		require.NoError(t, err)
	}
	gvr, _ := frameworkmesh.Resource("HTTPRoute")
	routes := r.api.Resource(gvr).Namespace("os-protected")
	check := func(paths ...string) {
		t.Helper()
		reconcile()
		route, err := routes.Get(ctx, "desktop-secrets-alice", meta.GetOptions{})
		if len(paths) == 0 {
			require.True(t, apierrors.IsNotFound(err))
			return
		}
		require.NoError(t, err)
		spec, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
		var got []string
		for _, m := range spec[0].(map[string]any)["matches"].([]any) {
			p, _, _ := unstructured.NestedString(m.(map[string]any), "path", "value")
			got = append(got, p)
		}
		require.Equal(t, paths, got)
	}
	check()
	require.NoError(t, store.Create(ctx, link))
	check("/ListSecret", "/CreateSecret")
	role.Rules[0].NonResourceURLs = []string{"/ListSecret?workspace=settings"}
	require.NoError(t, store.Update(ctx, role))
	check("/ListSecret")
	d.Spec.Template.Spec.ServiceAccountName = "default"
	require.NoError(t, store.Update(ctx, d))
	check()
	d.Spec.Template.Spec.ServiceAccountName = sa.Name
	require.NoError(t, store.Update(ctx, d))
	check("/ListSecret")
	require.NoError(t, unstructured.SetNestedField(user.Object, "Disabled", "status", "state"))
	_, err = users.Update(ctx, user, meta.UpdateOptions{})
	require.NoError(t, err)
	check()
	require.NoError(t, users.Delete(ctx, "alice", meta.DeleteOptions{}))
	check()
	require.NoError(t, unstructured.SetNestedField(user.Object, "Created", "status", "state"))
	user.SetUID("second-alice")
	_, err = users.Create(ctx, user, meta.CreateOptions{})
	require.NoError(t, err)
	check()
}
