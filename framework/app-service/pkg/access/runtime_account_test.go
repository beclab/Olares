package access

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestRuntimeAccount(t *testing.T) {
	data, err := os.ReadFile("../../.olares/config/cluster/deploy/appservice_runtime.yaml")
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "framework"}, Templates: []*chart.File{{Name: "templates/runtime.yaml", Data: data}}}
	for _, active := range []bool{false, true} {
		files, err := engine.Render(ch, chartutil.Values{"Values": map[string]any{"traffic": active}})
		require.NoError(t, err)
		d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(files["framework/templates/runtime.yaml"]), 4096)
		var sa core.ServiceAccount
		require.NoError(t, d.Decode(&sa))
		require.Equal(t, "app-service-runtime", sa.Name)
		require.Equal(t, "os-framework", sa.Namespace)
		var role rbac.ClusterRole
		require.NoError(t, d.Decode(&role))
		require.NotEmpty(t, role.Rules)
		var providerRules []rbac.PolicyRule
		for _, rule := range role.Rules {
			if len(rule.NonResourceURLs) > 0 {
				providerRules = append(providerRules, rule)
			}
			for _, v := range [][]string{rule.APIGroups, rule.Resources, rule.Verbs} {
				require.NotContains(t, v, "*")
			}
			for _, res := range rule.Resources {
				switch res {
				case "secrets", "pods/exec":
					t.Fatalf("unscoped access to %s", res)
				case "serviceaccounts/token":
					require.Equal(t, []string{"backup-password-reader"}, rule.ResourceNames)
				case "networkpolicies", "authorizationpolicies", "clienttrafficpolicies", "referencegrants", "appaccesspolicies", "appcapabilitysets":
					require.Subset(t, []string{"get", "list", "watch"}, rule.Verbs)
				}
			}
		}
		// Kubernetes must authorize every provider path before allowing the
		// installer to publish tenant ClusterRoles. Pin both methods and paths.
		require.ElementsMatch(t, []rbac.PolicyRule{
			{NonResourceURLs: strings.Fields(`/admin/* /api/* /apis/* /app-service/* /app-store/*
/bfl/* /capi/* /document/search* /file/* /gpus*
/headscale/* /CreateSecret?workspace=* /DeleteSecret?workspace=* /ListSecret?workspace=* /RetrieveSecret?workspace=*
/UpdateSecret?workspace=* /kapis/* /middleware/* /monitorsetting/* /notification/*
/olares/integration/native/tenant/* /provider/* /rag/* /seafhttp/* /seahub/*
/search/* /search3/config/options /server* /system/configuration/encoding /System/Configuration/encoding
/task/* /upload/* /v1/retrieval/* /vault* /videos/*`), Verbs: strings.Fields("get post put patch delete head options")},
			{NonResourceURLs: []string{"/headscale/policy/self-mesh"}, Verbs: []string{"update"}},
		}, providerRules)
		var binding rbac.ClusterRoleBinding
		require.NoError(t, d.Decode(&binding))
		require.Equal(t, role.Name, binding.RoleRef.Name)
		require.Equal(t, []rbac.Subject{{Kind: "ServiceAccount", Name: sa.Name, Namespace: sa.Namespace}}, binding.Subjects)
		require.ErrorIs(t, d.Decode(&role), io.EOF)
	}
}
