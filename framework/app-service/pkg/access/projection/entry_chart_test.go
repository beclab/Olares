package projection

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func entryChart(t *testing.T, values map[string]any) (map[string]*unstructured.Unstructured, error) {
	t.Helper()
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "os-framework"}}
	for _, name := range []string{"entry-channel", "gateway", "envoyproxy", "linkerd-pki-guardian-deployment"} {
		dir := "cluster/deploy"
		if name == "linkerd-pki-guardian-deployment" {
			dir = "linkerd/templates"
		}
		data, err := os.ReadFile("../../../../app-gateway/.olares/config/" + dir + "/" + name + ".yaml")
		require.NoError(t, err)
		ch.Templates = append(ch.Templates, &chart.File{Name: "templates/" + name + ".yaml", Data: data})
	}
	files, err := engine.RenderWithClientProvider(ch, chartutil.Values{"Values": values, "Release": map[string]any{"Namespace": "os-framework"}}, meshtest.Lookup(t))
	if err != nil {
		return nil, err
	}
	out := map[string]*unstructured.Unstructured{}
	for _, text := range files {
		dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(text)), 4096)
		for {
			o := new(unstructured.Unstructured)
			err := dec.Decode(o)
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			key := o.GetKind() + "/" + o.GetName()
			require.NotContains(t, out, key)
			out[key] = o
		}
	}
	return out, nil
}

func TestEntryChartStages(t *testing.T) {
	values := map[string]any{}
	render := func(n int) map[string]*unstructured.Unstructured {
		got, err := entryChart(t, values)
		require.NoError(t, err)
		ls, _, _ := unstructured.NestedSlice(got["Gateway/app-gateway"].Object, "spec", "listeners")
		require.Len(t, ls, n)
		return got
	}
	require.Equal(t, "pin", render(4)["ConfigMap/olares-entry-release"].GetAnnotations()["access.olares.io/installation"])
	entry := map[string]any{"guardianImage": "beclab/linkerd-pki-guardian@sha256:" + strings.Repeat("b", 64)}
	values["trafficEntry"] = entry
	prep := render(4)
	require.Contains(t, prep, "Service/app-gateway-l4-mtls")
	require.Contains(t, prep, "ValidatingAdmissionPolicyBinding/entry-signer.olares.io")
	rules, _, _ := unstructured.NestedSlice(prep["Role/olares-entry-mtls-reader"].Object, "rules")
	require.Equal(t, []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "resourceNames": []any{"olares-l4-agw-client"}, "verbs": []any{"get"}}}, rules)
	entry["listeners"] = false
	values["traffic"] = map[string]any{"uid": "stale"}
	got := render(4)
	require.Equal(t, "pin", got["ConfigMap/olares-entry-release"].GetAnnotations()["access.olares.io/installation"])
	kube, _, _ := unstructured.NestedMap(got["EnvoyProxy/app-gateway-envoy-proxy"].Object, "spec", "provider", "kubernetes")
	require.Equal(t, map[string]any{"name": "app-gateway-proxy"}, kube["envoyServiceAccount"])
	require.Equal(t, map[string]any{"type": "ClusterIP"}, kube["envoyService"])
	ports, _, _ := unstructured.NestedSlice(got["Service/app-gateway-l4-mtls"].Object, "spec", "ports")
	require.Len(t, ports, 2)
	listeners, _, _ := unstructured.NestedSlice(got["Gateway/app-gateway"].Object, "spec", "listeners")
	for j, policy := range []string{"app-gateway-l4-entry-mtls", "app-gateway-l4-authz-mtls"} {
		spec, _, _ := unstructured.NestedMap(got["ClientTrafficPolicy/"+policy].Object, "spec")
		l := listeners[j+2].(map[string]any)
		require.Equal(t, []int64{8443, 9444}[j], l["port"])
		require.Equal(t, l["port"], ports[j].(map[string]any)["targetPort"])
		require.Equal(t, l["name"], spec["targetRef"].(map[string]any)["sectionName"])
		from, _, _ := unstructured.NestedString(l, "allowedRoutes", "namespaces", "from")
		require.Equal(t, "Selector", from)
		mode, _, _ := unstructured.NestedString(spec, "tls", "clientValidation", "mode")
		require.Equal(t, "RequireAndVerify", mode)
	}
	guardian := func(objects map[string]*unstructured.Unstructured) string {
		d := objects["Deployment/linkerd-pki-guardian"]
		require.NotNil(t, d)
		containers, _, err := unstructured.NestedSlice(d.Object, "spec", "template", "spec", "containers")
		require.NoError(t, err)
		return containers[0].(map[string]any)["image"].(string)
	}
	pinned := guardian(got)
	require.Regexp(t, `^beclab/linkerd-pki-guardian@sha256:[0-9a-f]{64}$`, pinned)
	require.NotEqual(t, entry["guardianImage"], pinned)
	entry["guardianImage"] = "latest"
	require.Equal(t, pinned, guardian(render(4)))
}

func TestEntryGrantScope(t *testing.T) {
	entry := map[string]any{"guardianImage": "beclab/linkerd-pki-guardian@sha256:" + strings.Repeat("c", 64), "listeners": true, "routes": true}
	values := map[string]any{"trafficEntry": entry, "traffic": map[string]any{"uid": "pin"}}
	// Helm inputs cannot grant cross-namespace access, even for a valid tenant.
	for _, tenants := range []map[string]string{nil, {"user-space-alice": "alice-id"}, {"user-space-alice": "changed"}, {"user-space-bob": "alice-id"}, {"os-framework": "id"}} {
		entry["tenants"] = tenants
		got, err := entryChart(t, values)
		require.NoError(t, err)
		for _, obj := range got {
			require.NotEqual(t, "ReferenceGrant", obj.GetKind())
		}
	}
	got, err := entryChart(t, values)
	require.NoError(t, err)
	rules, _, _ := unstructured.NestedSlice(got["ClusterRole/olares-l4-entry-reader"].Object, "rules")
	require.NotEmpty(t, rules)
	for _, raw := range rules {
		r := raw.(map[string]any)
		require.NotContains(t, r["resources"], "secrets")
		require.Subset(t, []any{"get", "list", "watch"}, r["verbs"])
	}
}
