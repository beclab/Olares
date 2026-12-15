package security

import (
	"strconv"
	"strings"
	"testing"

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
	_, after, found := strings.Cut(conf, "listen 8190;")
	require.True(t, found)
	listener, _, _ := strings.Cut(after, "listen 8189;")
	for _, s := range []string{"$http_l5d_client_id != " + strconv.Quote("app-service-runtime.os-framework.serviceaccount.identity.os-mesh.cluster.local"), "$request_method != DELETE", "proxy_pass_request_headers off;", "location = /internal/lifecycle/cache", "location = /internal/lifecycle/data", "location / { return 404; }"} {
		require.Contains(t, listener, s)
	}
	raw, err := syaml.Marshal(docs["Service/files-service"])
	require.NoError(t, err)
	var svc corev1.Service
	require.NoError(t, syaml.Unmarshal(raw, &svc))
	key := types.NamespacedName{Namespace: "os-framework", Name: "files-service"}
	svc.Namespace = key.Namespace
	// The API server allocates this after rendering.
	svc.Spec.ClusterIP = "10.96.0.70"
	require.Equal(t, key.Name, svc.Name)
	require.Len(t, svc.Spec.Ports, 2)
	port := &svc.Spec.Ports[1]
	require.Equal(t, int32(8190), port.Port)
	require.Equal(t, intstr.FromInt32(8190), port.TargetPort)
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
