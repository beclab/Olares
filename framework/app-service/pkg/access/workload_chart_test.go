package access

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// Render actual release templates, including their cold-install lookup paths.
func workloadChart(t *testing.T, path, ns, name string, values map[string]any) (*core.PodTemplateSpec, error) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/workload.yaml", Data: data}}}
	if name == "app-service" {
		entry, err := os.ReadFile("../../../app-gateway/.olares/config/cluster/deploy/entry-channel.yaml")
		require.NoError(t, err)
		ch.Templates = append(ch.Templates, &chart.File{Name: "templates/entry.yaml", Data: entry})
	}
	proxy := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "l4-bfl-proxy", Namespace: "os-network", UID: "expected"}}
	lookup := meshtest.Lookup(t, meshtest.Entry("beclab/l4-bfl-proxy@sha256:"+strings.Repeat("a", 64)), proxy)
	files, err := engine.RenderWithClientProvider(ch, chartutil.Values{"Values": values, "Release": map[string]any{"Namespace": ns}}, lookup)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(files["release/templates/workload.yaml"])), 4096)
	for {
		var obj struct {
			Kind     string
			Metadata struct{ Name string }
			Spec     struct{ Template core.PodTemplateSpec }
		}
		err := dec.Decode(&obj)
		if err == io.EOF {
			t.Fatalf("missing workload %s", name)
		}
		require.NoError(t, err)
		if (obj.Kind == "Deployment" || obj.Kind == "StatefulSet" || obj.Kind == "DaemonSet") && obj.Metadata.Name == name {
			return &obj.Spec.Template, nil
		}
	}
}

func TestDesktopChart(t *testing.T) {
	const service = "../../.olares/config/cluster/deploy/appservice_deploy.yaml"
	const desktop = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml"
	values := map[string]any{"rootPath": "/data", "sharedlib": "/lib", "userspace": map[string]string{}, "bfl": map[string]string{"username": "alice"}}
	receiver := func() (*core.PodTemplateSpec, error) {
		return workloadChart(t, service, "os-framework", "app-service", values)
	}
	caller := func() (*core.PodTemplateSpec, error) {
		return workloadChart(t, desktop, "user-space-alice", "olares-app-deployment", values)
	}
	check := func(p *core.PodTemplateSpec, name, sa, key, val string, pinned bool) {
		require.Equal(t, sa, p.Spec.ServiceAccountName)
		require.Equal(t, "enabled", p.Annotations["linkerd.io/inject"])
		for _, c := range p.Spec.Containers {
			if c.Name == name {
				require.Contains(t, c.Env, core.EnvVar{Name: key, Value: val})
				if pinned {
					require.Contains(t, c.Image, "@sha256:")
				} else {
					require.NotEmpty(t, c.Image)
				}
				return
			}
		}
		t.Fatal("missing container")
	}
	p, err := caller()
	require.NoError(t, err)
	check(p, "user-service", "system-frontend", "TRAFFIC_DESKTOP_READ", "true", false)
	_, err = workloadChart(t, desktop, "user-space-bob", "olares-app-deployment", values)
	require.ErrorContains(t, err, "tenant namespace")
	p, err = receiver()
	require.NoError(t, err)
	check(p, "app-service", "app-service-runtime", "TRAFFIC_INSTALLATION_UID", "pin", true)
	check(p, "app-service", "app-service-runtime", "TRAFFIC_DESKTOP_UID", "pin", true)
	digest := "@sha256:" + strings.Repeat("a", 64)
	values["trafficDesktop"] = map[string]string{"image": "beclab/user-service" + digest}
	p, err = caller()
	require.NoError(t, err)
	check(p, "user-service", "system-frontend", "TRAFFIC_DESKTOP_READ", "true", true)
	_, err = workloadChart(t, desktop, "user-space-bob", "olares-app-deployment", values)
	require.ErrorContains(t, err, "tenant namespace")
	values["traffic"] = map[string]any{"uid": "stale", "desktopRead": true, "image": "beclab/app-service" + digest}
	p, err = receiver()
	require.NoError(t, err)
	check(p, "app-service", "app-service-runtime", "TRAFFIC_ENTRY_UID", "pin", true)
	values["trafficEntry"] = map[string]any{"routes": true}
	p, err = receiver()
	require.NoError(t, err)
	check(p, "app-service", "app-service-runtime", "TRAFFIC_DESKTOP_UID", "pin", true)
	values["traffic"].(map[string]any)["bflAppList"] = "false"
	p, err = receiver()
	require.NoError(t, err)
	check(p, "app-service", "app-service-runtime", "TRAFFIC_BFL_LIST_UID", "pin", true)
	values["traffic"].(map[string]any)["bflAppList"] = true
	p, err = receiver()
	require.NoError(t, err)
	check(p, "app-service", "app-service-runtime", "TRAFFIC_BFL_LIST_UID", "pin", true)
	values["terminusGlobalEnvs"] = map[string]string{"TRAFFIC_DESKTOP_UID": "foreign"}
	_, err = receiver()
	require.ErrorContains(t, err, "reserved")
}

func TestIntegrationChart(t *testing.T) {
	const path = "../../../integration/.olares/config/cluster/deploy/integration-native.yaml"
	config := map[string]string{"image": "beclab/integration-server@sha256:" + strings.Repeat("a", 64)}
	values := map[string]any{"trafficIntegration": config}
	render := func() (*core.PodTemplateSpec, error) {
		return workloadChart(t, path, "os-framework", "integration-api", values)
	}
	values["traffic"] = map[string]string{"uid": "stale"}
	p, err := render()
	require.NoError(t, err)
	require.Equal(t, "all-authenticated", p.Annotations["config.linkerd.io/default-inbound-policy"])
	require.Equal(t, "integration", p.Spec.ServiceAccountName)
	require.Equal(t, "integration-api", p.Labels["app"])
	require.Len(t, p.Spec.Containers, 1)
	require.Equal(t, "http://infisical-integration-reader.os-protected:8080", p.Spec.Containers[0].Env[0].Value)
	release := p.Spec.Containers[0].Image
	require.Regexp(t, `^beclab/integration-server(:[0-9]+\.[0-9]+\.[0-9]+[^ ]*|@sha256:[0-9a-f]{64})$`, release)
	config["image"] = "beclab/integration-server:latest"
	p, err = render()
	require.NoError(t, err)
	require.Equal(t, release, p.Spec.Containers[0].Image)
}

func TestBFLChart(t *testing.T) {
	const path = "../../../bfl/.olares/config/launcher/templates/bfl_deploy.yaml"
	digest := "@sha256:" + strings.Repeat("b", 64)
	values := map[string]any{"rootPath": "/data", "bfl": map[string]any{"username": "alice"}}
	render := func() (*core.PodTemplateSpec, error) {
		return workloadChart(t, path, "user-space-alice", "bfl", values)
	}
	old, err := render()
	require.NoError(t, err)
	values["trafficEntry"] = map[string]any{"bflImage": "beclab/bfl" + digest, "proxyImage": "beclab/l4-bfl-proxy" + digest, "deploymentUID": "forged"}
	tenant, err := render()
	require.NoError(t, err)
	for _, c := range tenant.Spec.Containers {
		if c.Name == "api" {
			require.Contains(t, c.Env, core.EnvVar{Name: "TRAFFIC_ENTRY_L4_READ_ONLY", Value: "true"})
		}
		for _, e := range c.Env {
			require.NotEqual(t, "TRAFFIC_ENTRY_DEPLOYMENT_UID", e.Name)
		}
	}
	values["bfl"].(map[string]any)["admin_user"] = true
	values["trafficEntry"].(map[string]any)["bflAppList"] = "false"
	admin, err := render()
	require.NoError(t, err)
	require.Equal(t, old.Spec.ServiceAccountName, admin.Spec.ServiceAccountName)
	values["trafficEntry"].(map[string]any)["bflAppList"] = true
	p, err := render()
	require.NoError(t, err)
	require.Equal(t, "enabled", p.Annotations["linkerd.io/inject"])
	require.Equal(t, "bytetrade-controller", p.Spec.ServiceAccountName)
	require.Len(t, p.Spec.Volumes, len(old.Spec.Volumes))
	require.Equal(t, old.Spec.Volumes[0], p.Spec.Volumes[0])
	v := p.Spec.Volumes[0]
	require.Equal(t, "integration-token", v.Name)
	tok := v.Projected.Sources[0].ServiceAccountToken
	require.Equal(t, "olares-integration-space-account", tok.Audience)
	require.EqualValues(t, 600, *tok.ExpirationSeconds)
	require.Equal(t, "token", tok.Path)
	for _, c := range append(p.Spec.InitContainers, p.Spec.Containers...) {
		mount := core.VolumeMount{Name: v.Name, MountPath: "/var/run/secrets/olares-integration", ReadOnly: true}
		if c.Name == "api" {
			require.Contains(t, c.VolumeMounts, mount)
			require.Contains(t, c.Env, core.EnvVar{Name: "TRAFFIC_ENTRY_DEPLOYMENT_UID", Value: "expected"})
			require.Contains(t, c.Env, core.EnvVar{Name: "TRAFFIC_INTEGRATION_NATIVE", Value: "true"})
			require.Contains(t, c.Env, core.EnvVar{Name: "TRAFFIC_BFL_LIST", Value: "true"})
			require.Contains(t, c.Env, core.EnvVar{Name: "OLARES_MESH_NAMESPACE", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.labels['linkerd.io/control-plane-ns']"}}})
		} else {
			for _, m := range c.VolumeMounts {
				require.NotEqual(t, v.Name, m.Name)
			}
		}
	}
	_, err = workloadChart(t, path, "user-space-bob", "bfl", values)
	require.ErrorContains(t, err, "tenant namespace")
}

func TestFilesChart(t *testing.T) {
	const path = "../../../files/.olares/config/cluster/deploy/files_deploy.yaml"
	values := map[string]any{"rootPath": "/data"}
	config := map[string]any{"files": true, "filesImage": "beclab/files-server@sha256:" + strings.Repeat("b", 64)}
	render := func() (*core.PodTemplateSpec, error) { return workloadChart(t, path, "os-framework", "files", values) }
	old, err := render()
	require.NoError(t, err)
	values["trafficIntegration"] = config
	p, err := render()
	require.NoError(t, err)
	require.Equal(t, "files-server", p.Spec.ServiceAccountName)
	require.Equal(t, "enabled", p.Annotations["linkerd.io/inject"])
	require.Len(t, p.Spec.Volumes, len(old.Spec.Volumes))
	require.Equal(t, old.Spec.Volumes[0], p.Spec.Volumes[0])
	v := p.Spec.Volumes[0]
	require.Equal(t, "olares-integration-files", v.Projected.Sources[0].ServiceAccountToken.Audience)
	for _, c := range append(p.Spec.InitContainers, p.Spec.Containers...) {
		mounted := false
		for _, m := range c.VolumeMounts {
			if m.Name == v.Name {
				mounted = m.ReadOnly && m.MountPath == "/var/run/secrets/olares-integration"
			}
		}
		require.Equal(t, c.Name == "files", mounted)
		if c.Name == "nginx" {
			require.EqualValues(t, 8189, c.Ports[0].ContainerPort)
		}
	}
	config["filesImage"] = "latest"
	again, err := render()
	require.NoError(t, err)
	for i, c := range p.Spec.Containers {
		if c.Name == "files" {
			require.Regexp(t, `^beclab/files-server(:v[0-9]+\.[0-9]+\.[0-9]+[^ ]*|@sha256:[0-9a-f]{64})$`, c.Image)
			require.Equal(t, old.Spec.Containers[i].Image, c.Image)
			require.Equal(t, c.Image, again.Spec.Containers[i].Image)
			return
		}
	}
	t.Fatal("missing Files receiver")
}

func TestFilesLifecycleChart(t *testing.T) {
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}}
	for _, name := range []string{"files-runtime", "files_deploy"} {
		b, err := os.ReadFile("../../../files/.olares/config/cluster/deploy/" + name + ".yaml")
		require.NoError(t, err)
		ch.Templates = append(ch.Templates, &chart.File{Name: "templates/" + name + ".yaml", Data: b})
	}
	values := map[string]any{"rootPath": "/data", "trafficIntegration": map[string]any{"files": true}}
	files, err := engine.Render(ch, chartutil.Values{"Values": values, "Release": map[string]any{"Namespace": "os-framework"}})
	require.NoError(t, err)
	var conf string
	var ports []core.ServicePort
	for _, content := range files {
		d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(content)), 4096)
		for {
			var obj struct {
				Kind     string
				Metadata struct{ Name string }
				Data     map[string]any
				Spec     struct{ Ports []core.ServicePort }
			}
			err := d.Decode(&obj)
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			if obj.Kind == "ConfigMap" && obj.Metadata.Name == "files-nginx-config" {
				conf, _ = obj.Data["default.conf"].(string)
			}
			if obj.Kind == "Service" && obj.Metadata.Name == "files-lifecycle" {
				ports = obj.Spec.Ports
			}
		}
	}
	require.Len(t, ports, 1)
	require.EqualValues(t, 8189, ports[0].Port)
	require.Equal(t, "lifecycle", ports[0].TargetPort.String())
	require.Contains(t, conf, "listen 8189;")
	require.Contains(t, conf, "proxy_pass_request_headers off;")
	require.Contains(t, conf, "if ($http_l5d_client_id != \"app-service-runtime.os-framework.serviceaccount.identity.os-mesh.cluster.local\") { return 403; }")
	require.Contains(t, conf, "if ($request_method != DELETE) { return 403; }")
	require.Equal(t, 2, strings.Count(conf, "location = /internal/lifecycle/"))
	for _, op := range []string{"cache", "data"} {
		require.Contains(t, conf, "if ($request_uri != \"/internal/lifecycle/"+op+"\") { return 403; }")
	}
}

func TestInstallerReceiverCharts(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("b", 64)
	v := map[string]any{"rootPath": "/data", "bfl": map[string]any{"username": "alice"}, "traffic": true,
		"trafficMiddleware": map[string]string{"image": "beclab/middleware-operator" + digest},
		"trafficRegistry":   map[string]string{"image": "beclab/system-server" + digest}}
	for _, tc := range []struct{ path, ns, workload, account, flag string }{
		{"../../../../platform/tapr/.olares/config/cluster/deploy/middleware_deploy.yaml", "os-platform", "tapr-middleware", "middleware-operator", "TRAFFIC_MIDDLEWARE"},
		{"../../../market/.olares/config/cluster/deploy/market_deploy.yaml", "os-framework", "market-deployment", "market-sa", ""},
	} {
		p, err := workloadChart(t, tc.path, tc.ns, tc.workload, v)
		require.NoError(t, err)
		require.Equal(t, tc.account, p.Spec.ServiceAccountName)
		require.Equal(t, "enabled", p.Annotations["linkerd.io/inject"])
		if tc.flag != "" {
			require.Contains(t, p.Spec.Containers[0].Env, core.EnvVar{Name: tc.flag, Value: "true"})
			require.Regexp(t, `^beclab/middleware-operator@sha256:[0-9a-f]{64}$`, p.Spec.Containers[0].Image)
			require.NotContains(t, p.Spec.Containers[0].Image, digest)
		}
	}
}

func TestDirectAuthChart(t *testing.T) {
	const base = "../../../authelia/.olares/config/cluster/deploy/"
	values := map[string]any{"rootPath": "/data"}
	render := func() (*core.PodTemplateSpec, error) {
		return workloadChart(t, base+"auth_backend_deploy.yaml", "os-framework", "authelia-backend", values)
	}
	before, err := render()
	require.NoError(t, err)
	require.Equal(t, "authelia-backend", before.Spec.ServiceAccountName)
	require.Equal(t, "enabled", before.Annotations["linkerd.io/inject"])
	image := "beclab/auth@sha256:" + strings.Repeat("c", 64)
	values["trafficAuth"] = map[string]any{"image": image}
	require.Contains(t, before.Spec.Containers[0].Env, core.EnvVar{Name: "OLARES_ENTRY_VERIFY", Value: "true"})
	values["traffic"] = map[string]any{"uid": "installation"}
	values["trafficEntry"] = map[string]any{"listeners": true}
	after, err := render()
	require.NoError(t, err)
	require.Equal(t, "authelia-backend", after.Spec.ServiceAccountName)
	require.Equal(t, "enabled", after.Annotations["linkerd.io/inject"])
	c := after.Spec.Containers[0]
	require.Equal(t, before.Spec.Containers[0].Image, c.Image)
	require.Regexp(t, `^beclab/auth(:1\.12\.9-[0-9a-f]+|@sha256:[0-9a-f]{64})$`, c.Image)
	require.Contains(t, c.Env, core.EnvVar{Name: "OLARES_ENTRY_VERIFY", Value: "true"})
	require.Equal(t, "metadata.labels['linkerd.io/control-plane-ns']", c.Env[1].ValueFrom.FieldRef.FieldPath)
	deploy, err := os.ReadFile(base + "auth_backend_deploy.yaml")
	require.NoError(t, err)
	upgrade := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/deploy.yaml", Data: deploy}}}
	_, err = engine.Render(upgrade, chartutil.Values{"Values": values, "Release": map[string]any{"Namespace": "os-framework", "IsUpgrade": true}})
	require.ErrorContains(t, err, "missing installation secrets")
	values["trafficAuth"] = map[string]any{"image": "beclab/auth:latest"}
	after, err = render()
	require.NoError(t, err)
	require.Equal(t, c.Image, after.Spec.Containers[0].Image)
	data, err := os.ReadFile(base + "auth_backend_identity.yaml")
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/roles.yaml", Data: data}}}
	files, err := engine.Render(ch, chartutil.Values{"Values": values, "Release": map[string]any{"Namespace": "os-framework"}})
	require.NoError(t, err)
	roles := files["release/templates/roles.yaml"]
	require.Equal(t, 2, strings.Count(roles, "resourceNames:"))
	require.NotContains(t, roles, "*")
	require.NotContains(t, roles, "serviceaccounts/token")
}

func TestProviderAuthHop(t *testing.T) {
	const base = "../../../system-server/.olares/config/cluster/deploy/system_provider.yaml"
	values := map[string]any{"trafficAuth": map[string]any{"image": "beclab/auth@sha256:" + strings.Repeat("c", 64)}}
	pod, err := workloadChart(t, base, "os-framework", "system-provider", values)
	require.NoError(t, err)
	require.Equal(t, "enabled", pod.Annotations["linkerd.io/inject"])
	require.Equal(t, "provider-sa", pod.Spec.ServiceAccountName)
	require.Contains(t, pod.Spec.Containers[0].Args, "--upstream=http://127.0.0.1:8080/")
	for _, component := range []string{"authelia/auth_backend", "authelia/lldap_backend", "download-server/download", "files/files", "market/market", "search3/search3"} {
		dir, name, _ := strings.Cut(component, "/")
		data, err := os.ReadFile("../../../" + dir + "/.olares/config/cluster/deploy/" + name + "_provider.yaml")
		require.NoError(t, err)
		ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/provider.yaml", Data: data}}}
		files, err := engine.Render(ch, chartutil.Values{"Values": values, "Release": map[string]any{"Namespace": "os-framework"}})
		require.NoError(t, err)
		conf := files["release/templates/provider.yaml"]
		require.Contains(t, conf, "listen 127.0.0.1:8080;")
		require.NotContains(t, conf, "listen 8080;")
		if name == "auth_backend" {
			require.Contains(t, conf, "proxy_set_header l5d-require-id authelia-backend.os-framework.serviceaccount.identity.os-mesh.cluster.local;")
			require.Contains(t, conf, "if ($request_method != POST)")
			require.Contains(t, conf, "^/(cli/)?api/reset/")
		}
	}
}
