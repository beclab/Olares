package trafficpolicy

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/internal/meshtest"
	"github.com/beclab/Olares/cli/pkg/release/app"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"
)

type renderedChart map[string]string

func (m renderedChart) require(t *testing.T, file string, fragments ...string) {
	t.Helper()
	if m[file] == "" {
		t.Fatalf("missing template %s", file)
	}
	for _, fragment := range fragments {
		if !strings.Contains(m[file], fragment) {
			t.Errorf("%s missing %q", file, fragment)
		}
	}
}

func (m renderedChart) object(t *testing.T, file, kind, name string) *unstructured.Unstructured {
	t.Helper()
	for _, manifest := range releaseutil.SplitManifests(m[file]) {
		var obj unstructured.Unstructured
		if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
			t.Fatalf("invalid object in %s: %v", file, err)
		}
		if obj.GetKind() == kind && obj.GetName() == name {
			return &obj
		}
	}
	t.Fatalf("%s missing %s/%s", file, kind, name)
	return nil
}

func renderRelease(t *testing.T, dir string, objects []runtime.Object, chartName, ns string, vals map[string]any, upgrade bool, wantErr string) renderedChart {
	t.Helper()
	chart, err := loader.Load(filepath.Join(dir, chartName))
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(chartName)
	if name == "launcher" {
		name = "launcher-alice"
	}
	opts := chartutil.ReleaseOptions{Name: name, Namespace: ns, IsUpgrade: upgrade, IsInstall: !upgrade, Revision: 1}
	if upgrade {
		opts.Revision = 2
	}
	values, err := chartutil.ToRenderValues(chart, vals, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := meshtest.NewLookup(objects...)
	output, err := engine.RenderWithClientProvider(chart, values, c)
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("%s: expected %q, got %v", chartName, wantErr, err)
		}
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	files := renderedChart{}
	if _, _, err := releaseutil.SortManifests(output, chartutil.DefaultVersionSet, releaseutil.InstallOrder); err != nil {
		t.Fatalf("invalid %s manifest: %v", chartName, err)
	}
	for path, manifest := range output {
		files[filepath.Base(path)] = manifest
	}
	return files
}

func TestMeshReleaseCharts(t *testing.T) {
	t.Chdir("../../..")
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := app.NewManager(root, out).Package(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, "wizard", "config")
	rollout := &Rollout{uid: "installation-a"}
	if err := rollout.BindFramework(dir); err != nil {
		t.Fatal(err)
	}
	var objects []runtime.Object
	for _, name := range []string{"appcapabilitysets", "appaccessrequests", "appaccesspolicies"} {
		objects = append(objects, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition",
			"metadata": map[string]any{"name": name + ".access.olares.io", "annotations": map[string]any{"helm.sh/resource-policy": "keep"}},
			"spec":     map[string]any{"versions": []any{map[string]any{"name": "v1alpha2"}}},
			"status":   map[string]any{"storedVersions": []any{"v1alpha2"}, "conditions": []any{map[string]any{"type": "Established", "status": "True"}}},
		}})
	}
	render := func(chartName, ns string, vals map[string]any, upgrade bool, wantErr string) renderedChart {
		t.Helper()
		return renderRelease(t, dir, objects, chartName, ns, vals, upgrade, wantErr)
	}
	const framework = "os-framework"
	legacy := map[string]any{"traffic": map[string]any{"uid": "stale"}}
	render(framework, framework, legacy, false, "missing or terminating traffic namespace")
	access := meshtest.Namespace(string(rollout.uid))
	objects = append(objects, access)
	render(framework, framework, nil, false, "missing traffic controller status")
	status := meshtest.Status(string(rollout.uid))
	objects = append(objects, status)
	owner := status.GetAnnotations()
	status.SetAnnotations(map[string]string{"access.olares.io/network-installation": string(rollout.uid), "meta.helm.sh/release-name": "foreign", "meta.helm.sh/release-namespace": Namespace})
	render(framework, framework, legacy, false, "does not belong to this installation")
	status.SetAnnotations(owner)
	access.SetUID("recreated")
	render(framework, framework, legacy, false, "does not belong to this installation")
	access.SetUID(rollout.uid)
	labels := access.GetLabels()
	access.SetLabels(nil)
	render(framework, framework, nil, false, "unmanaged traffic namespace")
	access.SetLabels(labels)
	render(framework, framework, nil, true, "cannot rotate missing installation secrets")
	installed := render(framework, framework, nil, false, "")
	auth := installed.object(t, "auth_backend_deploy.yaml", "Secret", "authelia-secrets")
	objects = append(objects, auth)
	// Helm upgrades reuse old values. None of these obsolete switches may disable the released policy.
	stale := map[string]any{
		"traffic":            map[string]any{"uid": "stale", "desktopRead": false, "bflAppList": false},
		"trafficEntry":       map[string]any{"automatic": false, "routes": false, "listeners": false},
		"trafficIntegration": map[string]any{"files": false}, "trafficDesktop": map[string]any{"marketOpen": false},
		"trafficAdmission": false, "trafficMarketOpen": false, "trafficAuth": false,
	}
	upgraded := render(framework, framework, stale, true, "")
	if !reflect.DeepEqual(auth.Object["data"], upgraded.object(t, "auth_backend_deploy.yaml", "Secret", "authelia-secrets").Object["data"]) {
		t.Fatal("upgrade changed authentication secrets")
	}
	for i, m := range []renderedChart{installed, upgraded} {
		m.require(t, "activation-guard.yaml", "launcher-activation.olares.io", "validationActions: [Deny]", "beclab/l4-bfl-proxy@sha256:")
		m.require(t, "entry-channel.yaml", "olares-entry-release", "installation-a", "mode: RequireAndVerify")
		m.require(t, "gateway.yaml", "name: l4-mtls", "name: l4-authz")
		m.require(t, "envoyproxy.yaml", "10080,19001,8443,9444")
		if _, ok := m["linkerd-pki-guardian-deployment.yaml"]; ok {
			t.Fatal("guardian still owned by framework")
		}
		render("linkerd", "os-mesh", nil, i == 1, "").require(t, "linkerd-pki-guardian-deployment.yaml", "TRAFFIC_ENTRY_MTLS")
		m.require(t, "appadmission_deploy.yaml", "TRAFFIC_ENTRY_UID", "installation-a")
		m.require(t, "appservice_deploy.yaml", "TRAFFIC_ENTRY_UID", "TRAFFIC_DESKTOP_UID", "TRAFFIC_BFL_LIST_UID", "TRAFFIC_INSTALLATION_UID", "installation-a")
		m.require(t, "auth_backend_deploy.yaml", "OLARES_ENTRY_VERIFY")
		m.require(t, "market_deploy.yaml", "market-desktop", "OLARES_MARKET_MESH_NAMESPACE")
		m.require(t, "files-runtime.yaml", "name: files-server")
		m.require(t, "files_deploy.yaml", "serviceAccountName: files-server", "listen 8189")
		m.require(t, "integration-native.yaml", "name: integration-api")
		m.require(t, "infisical_deploy.yaml", "linkerd.io/inject: enabled")
		for _, provider := range []string{"auth_backend", "lldap_backend", "market", "files", "download", "search3"} {
			m.require(t, provider+"_provider.yaml", "listen 127.0.0.1:8080;")
		}
	}
	entry := installed.object(t, "entry-channel.yaml", "ConfigMap", "olares-entry-release")
	annotations := entry.GetAnnotations()
	annotations["meta.helm.sh/release-name"] = framework
	annotations["meta.helm.sh/release-namespace"] = framework
	entry.SetAnnotations(annotations)
	access.SetUID("foreign")
	const ns = "user-space-alice"
	const desktop = "apps/system-apps"
	user := map[string]any{"bfl": map[string]any{"username": "alice", "admin_user": true}, "trafficEntry": false, "trafficDesktop": false}
	render("launcher", ns, user, false, "missing launcher Entry release")
	render(desktop, ns, user, false, "missing desktop Entry release")
	objects = append(objects, entry)
	render("launcher", ns, user, false, "does not belong to this installation")
	render(desktop, ns, user, false, "does not belong to this installation")
	access.SetUID(rollout.uid)
	render("launcher", ns, user, true, "without the installed launcher")
	launch := render("launcher", ns, user, false, "")
	launch.require(t, "bfl_deploy.yaml", "TRAFFIC_BFL_LIST", "TRAFFIC_INTEGRATION_NATIVE", "TRAFFIC_ENTRY_L4_IMAGE", "beclab/l4-bfl-proxy@sha256:", "name: integration-token")
	bfl := launch.object(t, "bfl_deploy.yaml", "StatefulSet", "bfl")
	a := bfl.GetAnnotations()
	a["meta.helm.sh/release-name"] = "launcher-alice"
	bfl.SetAnnotations(a)
	objects = append(objects, bfl, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"namespace": "os-network", "name": "l4-bfl-proxy", "uid": "proxy-id"}}})
	migrated := render("launcher", ns, user, true, "")
	migrated.require(t, "bfl_deploy.yaml", "TRAFFIC_ENTRY_DEPLOYMENT_UID", "proxy-id")
	claims := migrated.object(t, "bfl_deploy.yaml", "StatefulSet", "bfl").GetAnnotations()
	for _, volume := range []string{"userspace_pvc", "appcache_pvc", "dbdata_pvc"} {
		if a[volume] == "" || claims[volume] != a[volume] {
			t.Fatalf("launcher replaced %s", volume)
		}
	}
	tenant := map[string]any{"bfl": map[string]any{"username": "bob"}}
	second := render("launcher", "user-space-bob", tenant, false, "")
	second.require(t, "bfl_deploy.yaml", "TRAFFIC_ENTRY_L4_READ_ONLY", "TRAFFIC_INTEGRATION_NATIVE")
	if strings.Contains(second["bfl_deploy.yaml"], "TRAFFIC_ENTRY_DEPLOYMENT_UID") {
		t.Fatal("non-admin inherited L4 migration rights")
	}
	render(desktop, ns, user, false, "").require(t, "olares-app.yaml", "name: market-open", "TRAFFIC_MARKET_OPEN", "containerPort: 3011")
}
