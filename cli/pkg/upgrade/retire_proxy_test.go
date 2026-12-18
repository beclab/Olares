package upgrade

import (
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"os"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/release"
)

func TestRetireTenantProxy(t *testing.T) {
	legacy := &chart.Chart{Metadata: &chart.Metadata{Name: "systemserver", APIVersion: "v2", Version: "0.0.1"}}
	for _, n := range []string{"permission.yaml", "proxy.yaml", "systemserver_deploy.yaml"} {
		data, err := os.ReadFile("testdata/systemserver/" + n)
		require.NoError(t, err)
		legacy.Templates = append(legacy.Templates, &chart.File{Name: "templates/" + n, Data: data})
	}
	for _, name := range []string{"systemserver", "systemserver-alice"} {
		values, err := chartutil.ToRenderValues(legacy, map[string]interface{}{"bfl": map[string]interface{}{"username": "alice"}}, chartutil.ReleaseOptions{Name: name, Namespace: "user-space-alice"}, nil)
		require.NoError(t, err)
		docs, err := engine.Render(legacy, values)
		require.NoError(t, err)
		r := release.Release{Name: name, Namespace: "user-space-alice", Chart: legacy, Info: &release.Info{Status: release.StatusDeployed}}
		for _, doc := range docs {
			r.Manifest += doc + "\n"
		}
		require.NoError(t, checkTenantProxy(&r, name, "alice"))
		require.Error(t, checkTenantProxy(&r, name, "bob"))
		require.Error(t, checkTenantProxy(&r, "other", "alice"))
		for from, to := range map[string]string{
			"namespace: user-system-alice":          "namespace: user-system-bob",
			"name: secret":                          "name: unrelated",
			"name: sys-editor-role":                 "name: cluster-admin",
			"name: user-backend":                    "name: privileged",
			"serviceAccountName: bytetrade-sys-ops": "serviceAccountName: default",
			"kind: Deployment":                      "kind: DaemonSet",
			"kind: ClusterRoleBinding":              "kind: RoleBinding",
		} {
			bad := r
			bad.Manifest = strings.ReplaceAll(r.Manifest, from, to)
			require.NotEqual(t, r.Manifest, bad.Manifest)
			require.Error(t, checkTenantProxy(&bad, name, "alice"), from)
		}
		r.Hooks = []*release.Hook{{Name: "unexpected"}}
		require.Error(t, checkTenantProxy(&r, name, "alice"))
	}
}

func TestOrphanedProxyResources(t *testing.T) {
	ctx := t.Context()
	meta := metav1.ObjectMeta{Name: "user-backend", Namespace: "user-system-alice", UID: "legacy", Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": "systemserver-alice", "meta.helm.sh/release-namespace": "user-space-alice"}}
	sa := &core.ServiceAccount{ObjectMeta: meta}
	rb := &rbac.ClusterRoleBinding{ObjectMeta: *meta.DeepCopy(), RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: "backend:files-provider"}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: meta.Namespace, Name: meta.Name}}}
	rb.Name, rb.Namespace, rb.UID = "backend:alice:user-backend:files-provider", "", "binding"
	for _, fault := range []string{"", "foreign", "subject", "changed"} {
		t.Run(fault, func(t *testing.T) {
			a, b := sa.DeepCopy(), rb.DeepCopy()
			if fault == "foreign" {
				delete(a.Annotations, "meta.helm.sh/release-name")
			}
			if fault == "subject" {
				b.Subjects[0].Namespace = "user-system-bob"
			}
			c := fake.NewClientBuilder().WithObjects(a, b).Build()
			found, err := proxyInventory(ctx, c, "systemserver-alice", "alice")
			if fault == "foreign" || fault == "subject" {
				require.Error(t, err)
				require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(a), a))
				return
			}
			require.NoError(t, err)
			require.Len(t, found, 2)
			if fault == "changed" {
				require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(b), b))
				b.Subjects[0].Namespace = "user-system-bob"
				require.NoError(t, c.Update(ctx, b))
				require.Error(t, removeProxyRemainder(ctx, c, "systemserver-alice", "alice", found))
				require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(a), a))
				return
			}
			require.NoError(t, removeProxyRemainder(ctx, c, "systemserver-alice", "alice", found))
			found, err = proxyInventory(ctx, c, "systemserver-alice", "alice")
			require.NoError(t, err)
			require.Empty(t, found)
		})
	}
}

func TestUpgradeTenantPin(t *testing.T) {
	ctx := t.Context()
	bfl := &apps.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "bfl", Namespace: "user-space-alice", UID: "bfl", Annotations: map[string]string{
		"username": "alice", "meta.helm.sh/release-name": "launcher-alice", "meta.helm.sh/release-namespace": "user-space-alice",
	}}}
	u := &unstructured.Unstructured{Object: map[string]any{"kind": "User", "apiVersion": "iam.kubesphere.io/v1alpha2", "metadata": map[string]any{"name": "alice", "uid": "current"}}}
	ns := func(n, kind string) *core.Namespace {
		return &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n, UID: types.UID(n), Labels: map[string]string{
			"bytetrade.io/ns-owner": "alice", "bytetrade.io/ns-type": kind,
		}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	}
	space, system := ns(bfl.Namespace, "user-space"), ns("user-system-alice", "user-internal")
	system.Labels["bytetrade.io/ns-owner"] = "bob"
	c := fake.NewClientBuilder().WithObjects(space, system, u).Build()
	require.Error(t, trafficpolicy.BindUpgradeTenant(ctx, c, "alice", "current", bfl))
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(space), space))
	require.Empty(t, space.Labels["access.olares.io/tenant-uid"])
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(system), system))
	system.Labels["bytetrade.io/ns-owner"] = "alice"
	require.NoError(t, c.Update(ctx, system))
	require.Error(t, trafficpolicy.BindUpgradeTenant(ctx, c, "alice", "old", bfl))
	require.NoError(t, trafficpolicy.BindUpgradeTenant(ctx, c, "alice", "current", bfl))
	require.NoError(t, trafficpolicy.BindUpgradeTenant(ctx, c, "alice", "current", bfl))
	for _, n := range []*core.Namespace{space, system} {
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(n), n))
		require.Equal(t, "current", n.Labels["access.olares.io/tenant-uid"])
	}
}
