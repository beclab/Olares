package security

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func TestDesktopNativeBackendsStayUnmeshed(t *testing.T) {
	const hamiChart = "../../../../infrastructure/gpu/.olares/config/gpu/hami/"
	values := map[string]any{}
	raw, err := os.ReadFile(hamiChart + "values.yaml")
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(raw, &values))
	webui := values["webui"].(map[string]any)
	webui["podAnnotations"] = map[string]any{"linkerd.io/inject": "enabled", "test-label": "retained"}
	hami, err := renderMeshRelease(t, "hami", "kube-system", true, values,
		hamiChart+"templates/_helpers.tpl", hamiChart+"templates/webui/deployment.yaml", hamiChart+"templates/webui/service.yaml")
	require.NoError(t, err)
	checkDisabled := func(resource map[string]any) {
		t.Helper()
		mode, _, err := unstructured.NestedString(resource, "spec", "template", "metadata", "annotations", "linkerd.io/inject")
		require.NoError(t, err)
		require.Equal(t, "disabled", mode)
	}
	checkDisabled(hami["Deployment/hami-webui"])
	retained, _, err := unstructured.NestedString(hami["Deployment/hami-webui"], "spec", "template", "metadata", "annotations", "test-label")
	require.NoError(t, err)
	require.Equal(t, "retained", retained)

	headscale, err := renderMeshRelease(t, "os-framework", "os-network", true, map[string]any{},
		"../../../headscale/.olares/config/cluster/deploy/headscale.yaml")
	require.NoError(t, err)
	checkDisabled(headscale["Deployment/headscale"])
	conf, _, err := unstructured.NestedString(headscale["ConfigMap/headscale-nginx-config"], "data", "default.conf")
	require.NoError(t, err)
	require.Contains(t, conf, "listen 8002;")
	require.Contains(t, conf, "proxy_pass http://127.0.0.1:8000;")
	require.Contains(t, conf, "if ($desktop_headscale_allowed = 0) { return 404; }")
	require.NotContains(t, conf, "/bootstrap/tailscale-authkey")
	valuesRaw, _, err := unstructured.NestedFieldNoCopy(headscale["Service/headscale-desktop"], "spec", "ports")
	require.NoError(t, err)
	ports, ok := valuesRaw.([]any)
	require.True(t, ok)
	require.Len(t, ports, 1)
	require.Equal(t, "desktop-api", ports[0].(map[string]any)["targetPort"])
}
