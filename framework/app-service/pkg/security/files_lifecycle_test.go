package security

import (
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	syaml "sigs.k8s.io/yaml"
)

func TestFilesLifecycleTransport(t *testing.T) {
	docs, err := renderMeshManifests(t, map[string]any{"fs_type": "local"}, "../../../files/.olares/config/cluster/deploy/files_deploy.yaml")
	require.NoError(t, err)
	conf := docs["ConfigMap/files-nginx-config"]["data"].(map[string]any)["default.conf"].(string)
	require.NotContains(t, conf, "listen 8190;")
	require.Equal(t, 1, strings.Count(conf, "listen 8189;"))
	_, after, found := strings.Cut(conf, "listen 8189;")
	require.True(t, found)
	listener, legacy, found := strings.Cut(after, "listen 80 default_server;")
	require.True(t, found)
	const installer = "app-service-runtime.os-framework.serviceaccount.identity.os-mesh.cluster.local"
	require.Contains(t, legacy, "if ($http_l5d_client_id = \""+installer+"\") { return 403; }")
	require.Contains(t, listener, "location ^~ /internal/ { return 404; }")
	section := func(name string) string {
		_, body, ok := strings.Cut(listener, "location "+name+" {")
		require.True(t, ok)
		body, _, ok = strings.Cut(body, "\n  }")
		require.True(t, ok)
		return body
	}
	for op, url := range map[string]string{"cache": constants.AppCacheDirURL, "data": constants.AppDataDirURL} {
		path := "/internal/lifecycle/" + op
		require.Equal(t, "http://files-desktop.os-framework:8189"+path, url)
		body := section("= " + path)
		for _, s := range []string{"if ($http_l5d_client_id != \"" + installer + "\") { return 403; }", "if ($request_method != DELETE) { return 403; }", "if ($request_uri != \"" + path + "\") { return 403; }", "if ($http_x_bfl_user !~", "proxy_pass_request_headers off;", "proxy_set_header X-Bfl-User $http_x_bfl_user;", "client_max_body_size 1k;"} {
			require.Contains(t, body, s)
		}
		if op == "cache" {
			require.Contains(t, body, "if ($http_x_terminus_node !~")
			require.Contains(t, body, "proxy_pass http://127.0.0.1:8080/api/resources/cache/$http_x_terminus_node/;")
		} else {
			require.NotContains(t, body, "$http_x_terminus_node")
			require.Contains(t, body, "proxy_pass http://127.0.0.1:8080/api/resources/drive/Data/;")
		}
	}
	for _, name := range []string{"/", "/seahub/"} {
		body := section(name)
		for _, s := range []string{"$files_desktop_tenant = \"\"", "$http_x_bfl_user != $files_desktop_tenant", "$files_origin = \"\""} {
			require.Contains(t, body, s)
		}
	}
	require.Contains(t, section("/seahub/"), "$seahub_allowed = 0")
	require.Contains(t, listener, "proxy_set_header X-Bfl-User $files_desktop_tenant;")
	require.Contains(t, listener, "proxy_set_header X-Forwarded-Host $files_origin;")
	require.Len(t, docs["Service/files-service"]["spec"].(map[string]any)["ports"], 1)
	raw, err := syaml.Marshal(docs["Service/files-desktop"])
	require.NoError(t, err)
	var svc corev1.Service
	require.NoError(t, syaml.Unmarshal(raw, &svc))
	key := types.NamespacedName{Namespace: "os-framework", Name: "files-desktop"}
	svc.Namespace = key.Namespace
	// The API server allocates this after rendering.
	svc.Spec.ClusterIP = "10.96.0.70"
	require.Equal(t, key.Name, svc.Name)
	require.Len(t, svc.Spec.Ports, 1)
	port := &svc.Spec.Ports[0]
	require.Equal(t, int32(8189), port.Port)
	require.Equal(t, intstr.FromInt32(8189), port.TargetPort)
	for _, ready := range []bool{true, false} {
		if !ready {
			port.AppProtocol = nil
		}
		matched := 0
		for _, p := range BuildPlatformTrafficPolicies(key.Namespace, map[types.NamespacedName]*corev1.Service{key: &svc}) {
			switch p.Name {
			case "olares-platform-app-service-files-lifecycle-ingress":
				matched++
				if !ready {
					require.Empty(t, p.Spec.Ingress)
					continue
				}
				require.Len(t, p.Spec.Ingress, 1)
				rule := p.Spec.Ingress[0]
				require.Len(t, rule.From, 1)
				require.Equal(t, "app-service", rule.From[0].PodSelector.MatchLabels["tier"])
				require.Len(t, rule.Ports, 1)
				require.Equal(t, tcpPort(4143), rule.Ports[0])
			case "olares-platform-app-service-files-lifecycle-egress":
				matched++
				if !ready {
					require.Empty(t, p.Spec.Egress)
					continue
				}
				require.Len(t, p.Spec.Egress, 1)
				rule := p.Spec.Egress[0]
				require.Len(t, rule.To, 1)
				require.Equal(t, "files", rule.To[0].PodSelector.MatchLabels["app"])
				require.Len(t, rule.Ports, 1)
				require.Equal(t, tcpPort(4143), rule.Ports[0])
			}
		}
		require.Equal(t, 2, matched)
	}
}
