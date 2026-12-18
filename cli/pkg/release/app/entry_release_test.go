//go:build trafficbundle

package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/yaml"
)

func checkEntryFramework(t *testing.T, dist string, framework *chart.Chart, installed []runtime.Object, upgrade bool) {
	t.Helper()
	const ns = "os-framework"
	pin := "test-install"
	digest := "@sha256:" + strings.Repeat("a", 64)
	values := map[string]any{"rootPath": "/data", "sharedlib": "/lib", "userspace": map[string]any{}, "bfl": map[string]any{"username": "alice"},
		"traffic":            map[string]any{"uid": pin, "image": "beclab/app-service" + digest, "desktopRead": true, "bflAppList": true},
		"trafficDesktop":     map[string]any{"image": "beclab/user-service" + digest, "marketOpen": true},
		"trafficIntegration": map[string]any{"image": "beclab/integration-server" + digest, "filesImage": "beclab/files-server" + digest},
		"trafficEntry":       map[string]any{"automatic": true, "listeners": true, "routes": true, "bflImage": "beclab/bfl" + digest, "proxyImage": "beclab/l4-bfl-proxy" + digest, "proxyTag": "beclab/l4-bfl-proxy:v1", "guardianImage": "beclab/linkerd-pki-guardian" + digest},
	}
	for key, repo := range map[string]string{"trafficMarketOpen": "market-backend", "trafficAuth": "auth", "trafficAdmission": "app-admission"} {
		values[key] = map[string]any{"image": "beclab/" + repo + digest}
	}
	render := func(c *chart.Chart, name, namespace string, v map[string]any, up bool, objects ...runtime.Object) (map[string]string, error) {
		vals, e := chartutil.ToRenderValues(c, v, chartutil.ReleaseOptions{Name: name, Namespace: namespace, Revision: 1, IsInstall: !up, IsUpgrade: up}, nil)
		require.NoError(t, e)
		return engine.RenderWithClientProvider(c, vals, installedSettings{fake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)})
	}
	if upgrade {
		_, err := render(framework, ns, ns, values, true, installed...)
		require.ErrorContains(t, err, "cannot rotate missing installation secrets")
		data := map[string]any{}
		for _, key := range []string{"jwt_secret", "session_secret", "hmac_secret", "encryption_key", "redis_password", "pg_password", "nats_password", "probe_secret"} {
			data[key] = "Zml4dHVyZQ=="
		}
		installed = append(installed, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "authelia-secrets", "namespace": ns}, "data": data}})
	}
	files, err := render(framework, ns, ns, values, upgrade, installed...)
	require.NoError(t, err)
	_, manifests, err := releaseutil.SortManifests(files, chartutil.DefaultVersionSet, releaseutil.InstallOrder)
	require.NoError(t, err)
	var cfg *unstructured.Unstructured
	seen := map[string]bool{}
	for _, m := range manifests {
		if m.Head == nil || m.Head.Metadata == nil {
			continue
		}
		name := m.Head.Metadata.Name
		if m.Head.Kind == "ConfigMap" && name == "olares-entry-release" {
			cfg = new(unstructured.Unstructured)
			require.NoError(t, yaml.Unmarshal([]byte(m.Content), cfg))
		}
		if (m.Head.Kind == "Deployment" && name == "app-admission") || (m.Head.Kind == "StatefulSet" && name == "app-service") {
			require.Contains(t, m.Content, "TRAFFIC_ENTRY_UID")
			require.Contains(t, m.Content, pin)
			require.Contains(t, m.Content, "beclab/"+name+digest)
			seen[name] = true
		}
	}
	var combined string
	for _, body := range files {
		combined += body
	}
	require.Equal(t, 3, strings.Count(combined, "beclab/linkerd-pki-guardian"+digest))
	require.NotContains(t, combined, "beclab/linkerd-pki-guardian@sha256:50b18ca1")
	require.Contains(t, combined, "beclab/integration-server"+digest)
	require.Contains(t, combined, "beclab/files-server"+digest)
	require.Contains(t, combined, "beclab/market-backend"+digest)
	require.Contains(t, combined, "http://infisical-integration-reader.os-protected:8080")
	require.Len(t, seen, 2)
	require.NotNil(t, cfg)
	require.Equal(t, pin, cfg.GetAnnotations()["access.olares.io/installation"])
	a := cfg.GetAnnotations()
	a["meta.helm.sh/release-name"] = ns
	a["meta.helm.sh/release-namespace"] = ns
	cfg.SetAnnotations(a)
	access := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "os-app-access", "uid": pin}}}
	launcher, err := loader.Load(filepath.Join(dist, "wizard/config/launcher"))
	require.NoError(t, err)
	l4 := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "l4-bfl-proxy", "namespace": "os-network", "uid": "old-proxy"}}}
	platform, err := loader.Load(filepath.Join(dist, "wizard/config/os-platform"))
	require.NoError(t, err)
	platformValues := map[string]any{"rootPath": "/data", "trafficMiddleware": map[string]any{"image": "beclab/middleware-operator" + digest, "eventImage": "beclab/sys-event" + digest}}
	_, err = render(platform, "os-platform", "os-platform", platformValues, true)
	require.ErrorContains(t, err, "bootstrap Citus")
	secret := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "pgcluster-admin", "namespace": "os-platform"}}}
	platformFiles, err := render(platform, "os-platform", "os-platform", platformValues, true, secret)
	require.NoError(t, err)
	_, _, err = releaseutil.SortManifests(platformFiles, chartutil.DefaultVersionSet, releaseutil.InstallOrder)
	require.NoError(t, err)
	var components string
	for _, file := range platformFiles {
		components += file
	}
	require.Contains(t, components, "serviceAccountName: middleware-operator")
	require.Contains(t, components, "beclab/middleware-operator"+digest)
	require.Contains(t, components, "beclab/sys-event"+digest)
	operator := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": "middleware-operator", "namespace": "os-platform", "annotations": map[string]any{"meta.helm.sh/release-name": "os-platform", "meta.helm.sh/release-namespace": "os-platform"}}}}
	for _, admin := range []bool{true, false} {
		input := func() map[string]any {
			return map[string]any{"rootPath": "/data", "userspace": map[string]any{}, "bfl": map[string]any{"username": "alice", "admin_user": admin}}
		}
		files, err := render(launcher, "launcher-alice", "user-space-alice", input(), false, cfg, access, l4)
		require.NoError(t, err)
		var out string
		for _, body := range files {
			out += body
		}
		require.Contains(t, out, "beclab/bfl"+digest)
		require.Contains(t, out, "beclab/l4-bfl-proxy"+digest)
		require.Contains(t, out, "TRAFFIC_ENTRY_L4_TAG")
		require.Contains(t, out, "beclab/l4-bfl-proxy:v1")
		require.Contains(t, out, "TRAFFIC_BFL_LIST")
		require.Equal(t, admin, strings.Contains(out, "TRAFFIC_ENTRY_DEPLOYMENT_UID"))
		desktop, e := loader.Load(filepath.Join(dist, "wizard/config/apps/system-apps"))
		require.NoError(t, e)
		desktopFiles, e := render(desktop, "system-apps-alice", "user-space-alice", input(), upgrade, cfg, access, operator)
		require.NoError(t, e)
		var desktopOut string
		for _, file := range desktopFiles {
			desktopOut += file
		}
		require.Contains(t, desktopOut, "beclab/user-service"+digest)
		require.Contains(t, desktopOut, "TRAFFIC_MARKET_OPEN")
		require.Contains(t, desktopOut, "name: market-open")
		require.Contains(t, desktopOut, "name: olares-middleware-user-space")
		require.Contains(t, desktopOut, "name: olares-middleware-user-system")
		access.SetUID("replaced")
		_, e = render(desktop, "system-apps-alice", "user-space-alice", input(), upgrade, cfg, access, operator)
		require.ErrorContains(t, e, "does not belong")
		_, err = render(launcher, "launcher-alice", "user-space-alice", input(), false, cfg, access, l4)
		require.ErrorContains(t, err, "does not belong")
		access.SetUID("test-install")
	}
}
