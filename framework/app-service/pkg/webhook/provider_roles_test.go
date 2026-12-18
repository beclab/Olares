package webhook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// Render the same tenant templates for the inventory check and the Kubernetes
// escalation check. Include the caller charts that bind roles owned elsewhere.
func tenantProviderRBAC(t *testing.T, user string) ([]rbac.ClusterRole, []rbac.ClusterRoleBinding) {
	t.Helper()
	ns := "user-space-" + user
	values := map[string]any{
		"rootPath": "/data", "userspace": map[string]any{}, "bfl": map[string]any{"username": user},
	}
	entry := meshtest.Entry("beclab/l4-bfl-proxy@sha256:" + strings.Repeat("a", 64))
	lookup := meshtest.Lookup(t, entry)
	var roles []rbac.ClusterRole
	var bindings []rbac.ClusterRoleBinding
	for _, pattern := range []string{
		"../../../../apps/.olares/config/user/helm-charts/system-apps/templates/*.yaml",
		"../../../*/.olares/config/user/helm-charts/*/templates/provider.yaml",
		"../../../bfl/.olares/config/launcher/templates/*.yaml",
	} {
		paths, err := filepath.Glob(pattern)
		require.NoError(t, err)
		require.NotEmpty(t, paths)
		for _, path := range paths {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			ch := &chart.Chart{Metadata: &chart.Metadata{Name: "test"}, Templates: []*chart.File{{Name: "templates/role.yaml", Data: data}}}
			files, err := engine.RenderWithClientProvider(ch, map[string]any{"Values": values, "Release": map[string]any{"Namespace": ns, "Name": "tenant-" + user, "IsInstall": true}}, lookup)
			require.NoError(t, err, path)
			for _, doc := range releaseutil.SplitManifests(files["test/templates/role.yaml"]) {
				var typ metav1.TypeMeta
				require.NoError(t, yaml.Unmarshal([]byte(doc), &typ), path)
				switch typ.Kind {
				case "Service":
					var svc metav1.PartialObjectMetadata
					require.NoError(t, yaml.Unmarshal([]byte(doc), &svc), path)
					require.NotContains(t, []string{"infisical", "monitoring", "vault"}, svc.Name, path)
				case "ClusterRole":
					var role rbac.ClusterRole
					require.NoError(t, yaml.Unmarshal([]byte(doc), &role), path)
					for _, rule := range role.Rules {
						require.NotContains(t, rule.NonResourceURLs, "*", path)
						require.NotContains(t, rule.Verbs, "*", path)
					}
					roles = append(roles, role)
				case "ClusterRoleBinding":
					var b rbac.ClusterRoleBinding
					require.NoError(t, yaml.Unmarshal([]byte(doc), &b), path)
					bindings = append(bindings, b)
				}
			}
		}
	}
	return roles, bindings
}

func TestTenantProviderInventory(t *testing.T) {
	for _, user := range []string{"alice", "bob"} {
		roles, bindings := tenantProviderRBAC(t, user)
		ns := "user-space-" + user
		var names, refs []string
		for _, r := range roles {
			names = append(names, r.Name)
		}
		for _, b := range bindings {
			require.Equal(t, "ClusterRole", b.RoleRef.Kind)
			require.Contains(t, names, b.RoleRef.Name, b.Name)
			refs = append(refs, b.RoleRef.Name)
			require.NotEmpty(t, b.Subjects)
			for _, s := range b.Subjects {
				if s.Kind == "User" {
					require.Equal(t, user, s.Name)
				} else {
					require.Equal(t, "ServiceAccount", s.Kind)
					require.Equal(t, ns, s.Namespace)
				}
			}
		}
		var bound []string
		for _, suffix := range strings.Fields("authelia-frontend-svc authelia-frontend-domain bfl-svc files-frontend-domain-share headscale-svc market-provider-svc secret-dashboard-provider-svc secret-settings-provider-svc") {
			bound = append(bound, user+":"+suffix)
		}
		bound = append(bound, ns+":bfl", ns+":space-account", ns+":backup-password")
		require.ElementsMatch(t, bound, refs)
		// External charts and provider discovery bind these on demand.
		require.ElementsMatch(t, append(bound, user+":desktop", ns+":desktop", user+":dashboard", user+":edge-desktop-provider-svc", user+":prometheus-k8s"), names)
	}
}
