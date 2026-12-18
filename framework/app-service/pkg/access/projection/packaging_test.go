package projection

import (
	"io"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	rbac "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestControllerChart(t *testing.T) {
	data, err := os.ReadFile("../../../.olares/config/cluster/deploy/traffic-controller.yaml")
	require.NoError(t, err)
	require.NotContains(t, string(data), "{{", "the access resources must be static YAML")
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "os-framework"}, Templates: []*chart.File{{Name: "templates/controller.yaml", Data: data}}}
	files, err := engine.Render(ch, chartutil.Values{"Values": map[string]any{}})
	require.NoError(t, err)
	text := files["os-framework/templates/controller.yaml"]
	require.Equal(t, string(data), text)
	require.NotContains(t, text, "access-publisher")
	require.NotContains(t, text, "kind: Namespace")
	roles := map[string][]rbac.PolicyRule{}
	key := func(ns, name string) string { return ns + "/" + name }
	for _, r := range access.WriterRoles() {
		roles[key(r.Namespace, r.Name)] = r.Rules
	}
	bindings := maps.Clone(roles)
	accounts := maps.Clone(roles)
	delete(accounts, key(access.Namespace, access.Executor))
	dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(text)), 4096)
	count := map[string]int{}
	for {
		var o unstructured.Unstructured
		err := dec.Decode(&o)
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		count[o.GetKind()]++
		k := key(o.GetNamespace(), o.GetName())
		switch o.GetKind() {
		case "Role", "ClusterRole":
			var role rbac.Role
			require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &role))
			require.Contains(t, roles, k)
			require.Equal(t, roles[k], role.Rules, k)
			delete(roles, k)
		case "RoleBinding", "ClusterRoleBinding":
			var b rbac.RoleBinding
			require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &b))
			require.Contains(t, bindings, k)
			delete(bindings, k)
			require.Equal(t, rbac.GroupName, b.RoleRef.APIGroup)
			require.Equal(t, "Role", b.RoleRef.Kind)
			require.Equal(t, o.GetName(), b.RoleRef.Name)
			require.Equal(t, []rbac.Subject{{Kind: "ServiceAccount", Namespace: access.Namespace, Name: o.GetName()}}, b.Subjects)
		case "Namespace":
			require.Equal(t, access.Namespace, o.GetName())
			require.Equal(t, "restricted", o.GetLabels()["pod-security.kubernetes.io/enforce"])
			require.Equal(t, "keep", o.GetAnnotations()["helm.sh/resource-policy"])
		case "ServiceAccount":
			require.Contains(t, accounts, k)
			delete(accounts, k)
			require.Equal(t, "keep", o.GetAnnotations()["helm.sh/resource-policy"])
			require.Equal(t, false, o.Object["automountServiceAccountToken"])
		default:
			t.Fatalf("unexpected object %s", o.GetKind())
		}
	}
	require.Empty(t, roles)
	require.Empty(t, bindings)
	require.Empty(t, accounts)
	require.Equal(t, 2, count["RoleBinding"])
	require.Equal(t, 1, count["ServiceAccount"])
	require.Zero(t, count["Lease"])
	require.Zero(t, count["Namespace"])
	require.Zero(t, count["Deployment"])
	require.Zero(t, count["ClusterRoleBinding"])
}
