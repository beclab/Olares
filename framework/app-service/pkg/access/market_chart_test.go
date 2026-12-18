package access

import (
	"os"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestMarketOpenChart(t *testing.T) {
	const market = "../../../market/.olares/config/cluster/deploy/market_deploy.yaml"
	const desktop = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml"
	const ns = "user-space-alice"
	digest := "@sha256:" + strings.Repeat("a", 64)
	d := map[string]any{"image": "beclab/user-service" + digest}
	v := map[string]any{"rootPath": "/data", "userspace": map[string]string{}, "bfl": map[string]string{"username": "alice"}, "trafficDesktop": d}
	data, err := os.ReadFile(desktop)
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/app.yaml", Data: data}}}
	service := func() *core.Service {
		f, err := engine.RenderWithClientProvider(ch, chartutil.Values{"Values": v, "Release": map[string]any{"Namespace": ns}}, meshtest.Lookup(t, meshtest.Entry("unused")))
		require.NoError(t, err)
		for _, part := range strings.Split(f["release/templates/app.yaml"], "\n---") {
			if !strings.Contains(part, "name: market-open") {
				continue
			}
			var svc core.Service
			require.NoError(t, yaml.Unmarshal([]byte(part), &svc))
			return &svc
		}
		return nil
	}
	require.NotNil(t, service())
	d["marketOpen"] = "false"
	require.NotNil(t, service())
	d["marketOpen"] = true
	p, err := workloadChart(t, desktop, ns, "olares-app-deployment", v)
	require.NoError(t, err)
	svc := service()
	require.NotNil(t, svc)
	require.Equal(t, ns, svc.Namespace)
	require.Equal(t, p.Labels["app"], svc.Spec.Selector["app"])
	require.Len(t, svc.Spec.Ports, 1)
	require.EqualValues(t, 3010, svc.Spec.Ports[0].Port)
	require.EqualValues(t, 3011, svc.Spec.Ports[0].TargetPort.IntVal)
	field := &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.labels['linkerd.io/control-plane-ns']"}}
	env := map[string][]core.EnvVar{}
	for _, c := range p.Spec.Containers {
		env[c.Name] = c.Env
		if c.Name == "user-service" {
			require.Contains(t, c.Ports, core.ContainerPort{Name: "market-launch", ContainerPort: svc.Spec.Ports[0].TargetPort.IntVal, Protocol: core.ProtocolTCP})
		}
	}
	require.Contains(t, env["user-service"], core.EnvVar{Name: "TRAFFIC_MARKET_OPEN", Value: "true"})
	require.Contains(t, env["user-service"], core.EnvVar{Name: "OLARES_DESKTOP_MESH_NAMESPACE", ValueFrom: field})

	caller := func() (*core.PodTemplateSpec, error) {
		return workloadChart(t, market, "os-framework", "market-deployment", v)
	}
	p, err = caller()
	require.NoError(t, err)
	release := p.Spec.Containers[0].Image
	require.Regexp(t, `^beclab/market-backend(:v[0-9]+\.[0-9]+\.[0-9]+[^ ]*|@sha256:[0-9a-f]{64})$`, release)
	m := map[string]string{"image": "beclab/market-backend" + digest}
	v["trafficMarketOpen"] = m
	v["traffic"] = true
	p, err = caller()
	require.NoError(t, err)
	require.Contains(t, p.Spec.Containers[0].Env, core.EnvVar{Name: "OLARES_MARKET_MESH_NAMESPACE", ValueFrom: field})
	v["trafficEntry"] = map[string]any{"routes": true}
	p, err = caller()
	require.NoError(t, err)
	require.Equal(t, release, p.Spec.Containers[0].Image)
	require.Contains(t, p.Spec.Containers[0].Env, core.EnvVar{Name: "OLARES_MARKET_MESH_NAMESPACE", ValueFrom: field})
	m["image"] = "beclab/market-backend:latest"
	p, err = caller()
	require.NoError(t, err)
	require.Equal(t, release, p.Spec.Containers[0].Image)
}
