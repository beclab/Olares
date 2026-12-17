//go:build trafficbundle

package app

import (
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/releaseutil"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"

	"sigs.k8s.io/yaml"
)

// Validate the direct receiver addresses in the rendered tenant charts.
func checkSystemAppPaths(t *testing.T, chart string, manifests []releaseutil.Manifest, user string) {
	t.Helper()
	space, system := "user-space-"+user, "user-system-"+user
	get := func(kind, name string, into any) {
		t.Helper()
		var matches []string
		for _, m := range manifests {
			if m.Head != nil && m.Head.Metadata != nil && m.Head.Kind == kind && m.Head.Metadata.Name == name {
				matches = append(matches, m.Content)
			}
		}
		require.Equal(t, 1, len(matches), "%s %s/%s", chart, kind, name)
		require.NoError(t, yaml.Unmarshal([]byte(matches[0]), into))
	}
	direct := func(pod core.PodSpec, container string) {
		t.Helper()
		env := map[string]string{}
		for _, c := range pod.Containers {
			if c.Name == container {
				for _, v := range c.Env {
					require.NotContains(t, env, v.Name)
					env[v.Name] = v.Value
				}
			}
		}
		require.Equal(t, "app-service.os-framework", env["APP_SERVICE_SERVICE_HOST"])
		require.Equal(t, "6755", env["APP_SERVICE_SERVICE_PORT"])
	}
	for _, m := range manifests {
		require.NotContains(t, m.Content, "system-server.user-system-")
		require.NotContains(t, m.Content, "app: systemserver")
		require.NotContains(t, m.Content, "name: user-backend")
	}
	switch chart {
	case "launcher":
		var bfl apps.StatefulSet
		get("StatefulSet", "bfl", &bfl)
		require.Equal(t, space, bfl.Namespace)
		direct(bfl.Spec.Template.Spec, "api")
	case "apps/system-apps":
		var desktop apps.Deployment
		get("Deployment", "olares-app-deployment", &desktop)
		require.Equal(t, space, desktop.Namespace)
		direct(desktop.Spec.Template.Spec, "user-service")
		var role struct {
			Metadata struct{ Annotations map[string]string }
		}
		get("ClusterRole", user+":app-service-provider-svc", &role)
		require.Equal(t, system+"/app-service", role.Metadata.Annotations["provider-registry-ref"])
		require.Equal(t, "app-service.os-framework:6755", role.Metadata.Annotations["provider-service-ref"])
	}
}
