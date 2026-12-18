package projection

import (
	"os"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestLauncherChartUpgrade(t *testing.T) {
	b, err := os.ReadFile("../../../../bfl/.olares/config/launcher/templates/bfl_deploy.yaml")
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "launcher"}, Templates: []*chart.File{{Name: "templates/bfl.yaml", Data: b}}}
	release := map[string]any{"Namespace": "user-space-alice", "Name": "launcher-alice"}
	bfl := map[string]any{"username": "alice"}
	v := map[string]any{"bfl": bfl, "rootPath": "/data"}
	render := func(objects ...runtime.Object) (*unstructured.Unstructured, error) {
		c := meshtest.Lookup(t, append(objects, meshtest.Entry("beclab/l4-bfl-proxy@sha256:"+strings.Repeat("b", 64)))...)
		files, err := engine.RenderWithClientProvider(ch, chartutil.Values{"Release": release, "Values": v}, c)
		if err != nil {
			return nil, err
		}
		d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(files["launcher/templates/bfl.yaml"])), 4096)
		for {
			var o unstructured.Unstructured
			require.NoError(t, d.Decode(&o))
			if o.GetKind() == "StatefulSet" {
				return &o, nil
			}
		}
	}
	original, err := render()
	require.NoError(t, err)
	a := original.GetAnnotations()
	a["meta.helm.sh/release-name"] = "launcher-alice"
	original.SetAnnotations(a)
	digest := "@sha256:" + strings.Repeat("a", 64)
	v["trafficEntry"] = map[string]any{"bflImage": "beclab/bfl" + digest, "proxyImage": "beclab/l4-bfl-proxy" + digest}
	release["IsUpgrade"] = true
	_, err = render()
	require.ErrorContains(t, err, "installed launcher")
	next, err := render(original)
	require.NoError(t, err)
	delete(a, "meta.helm.sh/release-name")
	require.Equal(t, a, next.GetAnnotations())
	bfl["userspace_pvc"] = "other"
	_, err = render(original)
	require.ErrorContains(t, err, "storage identity")
	delete(bfl, "userspace_pvc")
	a["meta.helm.sh/release-name"] = "launcher-alice"
	a["dbdata_pvc"] = "other"
	original.SetAnnotations(a)
	_, err = render(original)
	require.ErrorContains(t, err, "mounted volume")
}
