package projection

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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
)

type chartLookup struct{ dynamic.Interface }

func (c chartLookup) GetClientFor(version, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	gv, err := schema.ParseGroupVersion(version)
	namespaced := true
	switch kind {
	case "Namespace", "ValidatingWebhookConfiguration", "ValidatingAdmissionPolicyBinding", "ValidatingAdmissionPolicy", "ApplicationManager":
		namespaced = false
	}
	resource := strings.ToLower(kind) + "s"
	if kind == "ValidatingAdmissionPolicy" {
		resource = "validatingadmissionpolicies"
	}
	return c.Resource(gv.WithResource(resource)), namespaced, err
}

func entryChart(t *testing.T, values map[string]any) (map[string]*unstructured.Unstructured, error) {
	t.Helper()
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "os-framework"}}
	for _, name := range []string{"entry-channel", "gateway", "envoyproxy", "linkerd-pki-guardian-deployment"} {
		data, err := os.ReadFile("../../../../app-gateway/.olares/config/cluster/deploy/" + name + ".yaml")
		require.NoError(t, err)
		ch.Templates = append(ch.Templates, &chart.File{Name: "templates/" + name + ".yaml", Data: data})
	}
	scheme := runtime.NewScheme()
	require.NoError(t, core.AddToScheme(scheme))
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-alice", UID: "alice-id", Labels: map[string]string{"gateway.olares.io/entry-enabled": "true"}}}
	files, err := engine.RenderWithClientProvider(ch, chartutil.Values{"Values": values}, chartLookup{fake.NewSimpleDynamicClient(scheme, ns)})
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
	require.Len(t, render(2), 3)
	entry := map[string]any{"guardianImage": "beclab/linkerd-pki-guardian@sha256:" + strings.Repeat("b", 64)}
	values["trafficEntry"] = entry
	prep := render(2)
	require.NotContains(t, prep, "Service/app-gateway-l4-mtls")
	require.Contains(t, prep, "ValidatingAdmissionPolicyBinding/entry-signer.olares.io")
	rules, _, _ := unstructured.NestedSlice(prep["Role/olares-entry-mtls-reader"].Object, "rules")
	require.Equal(t, []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "resourceNames": []any{"olares-l4-agw-client"}, "verbs": []any{"get"}}}, rules)
	entry["listeners"] = true
	_, err := entryChart(t, values)
	require.ErrorContains(t, err, "handoff")
	values["traffic"] = map[string]any{"uid": "pin"}
	got := render(4)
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
	for _, tenants := range []map[string]string{nil, {"user-space-alice": "changed"}, {"user-space-bob": "alice-id"}, {"os-framework": "id"}} {
		entry["tenants"] = tenants
		_, err := entryChart(t, values)
		require.Error(t, err)
	}
	entry["tenants"] = map[string]string{"user-space-alice": "alice-id"}
	got, err := entryChart(t, values)
	require.NoError(t, err)
	grant := got["ReferenceGrant/entry-auth-user-space-alice"]
	require.Equal(t, "os-framework", grant.GetNamespace())
	to, _, _ := unstructured.NestedSlice(grant.Object, "spec", "to")
	require.Equal(t, []any{map[string]any{"group": "", "kind": "Service", "name": "authelia-backend"}}, to)
	rules, _, _ := unstructured.NestedSlice(got["ClusterRole/olares-l4-entry-reader"].Object, "rules")
	require.NotEmpty(t, rules)
	for _, raw := range rules {
		r := raw.(map[string]any)
		require.NotContains(t, r["resources"], "secrets")
		require.Subset(t, []any{"get", "list", "watch"}, r["verbs"])
	}
}
