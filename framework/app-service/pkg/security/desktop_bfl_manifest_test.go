package security

import (
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestDesktopBFLCompatibilityServices(t *testing.T) {
	const file = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/bfl-myapps-compat.yaml"
	scheme := runtime.NewScheme()
	require.NoError(t, core.AddToScheme(scheme))
	render := func(tenant, namespace, inventory string) (map[string]map[string]any, error) {
		t.Helper()
		var objects []runtime.Object
		if inventory != "" {
			objects = append(objects, &core.ConfigMap{
				ObjectMeta: meta.ObjectMeta{Namespace: "os-framework", Name: "olares-framework-policy"},
				Data:       map[string]string{"inventory": inventory},
			})
		}
		kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, objects...)}
		values := map[string]any{"bfl": map[string]any{"username": tenant}}
		return renderMeshWithCluster(t, "system-apps", namespace, false, values, kube, file)
	}

	for _, inventory := range []string{"", "{}", `{"directAuth":false}`} {
		services, err := render("alice", "user-space-alice", inventory)
		require.NoError(t, err)
		require.Empty(t, services)
	}

	const direct = `{"directAuth":true}`
	for _, tenant := range []string{"alice", "bob"} {
		space := "user-space-" + tenant
		services, err := render(tenant, space, direct)
		require.NoError(t, err)
		require.Empty(t, services)
	}
	_, err := render("alice", "user-space-bob", direct)
	require.ErrorContains(t, err, "owning tenant namespace")
}
