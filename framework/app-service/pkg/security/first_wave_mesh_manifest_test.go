package security

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFilesDeploymentRollsAfterFrameworkMeshActivation(t *testing.T) {
	const files = "../../../files/.olares/config/cluster/deploy/files_deploy.yaml"
	const marker = "traffic.olares.io/mesh-ready"
	var initial map[string]any
	for _, strict := range []bool{false, true} {
		docs, err := renderMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{"strict": strict}, "fs_type": "jfs"}, files)
		require.NoError(t, err)
		daemon := docs["DaemonSet/files"]
		template := daemon["spec"].(map[string]any)["template"].(map[string]any)
		annotations := template["metadata"].(map[string]any)["annotations"].(map[string]any)
		if (annotations[marker] == "true") != strict || annotations["linkerd.io/inject"] != "enabled" ||
			annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
			t.Fatalf("unexpected Files mesh stage strict=%t: %v", strict, annotations)
		}
		delete(annotations, marker)
		if strict && !reflect.DeepEqual(initial, daemon) {
			t.Fatal("Files mesh rollout changed the DaemonSet beyond its enrollment marker")
		}
		initial = daemon
	}
}

func TestMonitoringHTTPEnrollsAfterFrameworkMeshActivation(t *testing.T) {
	const monitor = "../../../monitor/.olares/config/cluster/deploy/ks_server_deploy.yaml"
	const marker = "traffic.olares.io/mesh-ready"
	for _, strict := range []bool{false, true} {
		docs, err := renderMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{"strict": strict}}, monitor)
		require.NoError(t, err)
		deployment := docs["Deployment/monitoring-server-deployment"]["spec"].(map[string]any)
		template := deployment["template"].(map[string]any)["metadata"].(map[string]any)
		annotations := template["annotations"].(map[string]any)
		if (annotations[marker] == "true") != strict || annotations["linkerd.io/inject"] != "enabled" ||
			annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" ||
			annotations["config.linkerd.io/default-inbound-policy"] != "cluster-authenticated" {
			t.Fatalf("unexpected monitoring mesh stage strict=%t: %v", strict, annotations)
		}
		service := docs["Service/monitoring-server"]["spec"].(map[string]any)
		port := service["ports"].([]any)[0].(map[string]any)
		if port["port"] != 80 || port["targetPort"] != 8000 || port["appProtocol"] != "http" {
			t.Fatalf("unexpected monitoring HTTP Service: %v", port)
		}
	}
}

func TestDownloadUsesNativeIntegrationCookieEndpoint(t *testing.T) {
	docs, err := renderMeshManifests(t, map[string]any{}, "../../../download-server/.olares/config/cluster/deploy/download_deploy.yaml")
	require.NoError(t, err)
	spec := docs["DaemonSet/download"]["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	for _, container := range spec["containers"].([]any) {
		c := container.(map[string]any)
		if c["name"] == "download-server" {
			require.Contains(t, c["env"], map[string]any{"name": "INTEGRATION_PROVIDER_URL", "value": "http://integration-api.os-protected:8090/native"})
			return
		}
	}
	t.Fatal("missing download-server container")
}

func TestSystemWorkloadsRenderNativeLinkerdWithoutTrafficExclusions(t *testing.T) {
	for _, tc := range []struct {
		template    string
		workload    string
		account     string
		opaquePorts string
		inbound     string
	}{
		{"../../../system-server/.olares/config/cluster/deploy/system_provider.yaml", "Deployment/system-provider", "provider-sa", "", ""},
		{"../../../files/.olares/config/cluster/deploy/files_deploy.yaml", "DaemonSet/files", "os-internal", "445", ""},
		{"../../../download-server/.olares/config/cluster/deploy/download_deploy.yaml", "DaemonSet/download", "download-cluster-view", "6888", ""},
		{"../../../backup-server/.olares/config/cluster/deploy/backup_server.yaml", "Deployment/backup", "backup-cluster-view", "", ""},
		{"../../../search3/.olares/config/cluster/deploy/search3_server_deploy.yaml", "Deployment/search3", "os-internal", "", "cluster-authenticated"},
		{"../../../search3/.olares/config/cluster/deploy/search3_server_deploy.yaml", "DaemonSet/search3monitor", "os-internal", "", ""},
	} {
		t.Run(tc.workload, func(t *testing.T) {
			docs, err := renderMeshManifests(t, map[string]any{
				"backup":  map[string]any{"is_cloud_version": false},
				"fs_type": "fuse",
			}, tc.template)
			require.NoError(t, err)
			pod := docs[tc.workload]["spec"].(map[string]any)["template"].(map[string]any)
			metadata := pod["metadata"].(map[string]any)
			annotations := metadata["annotations"].(map[string]any)
			if annotations["linkerd.io/inject"] != "enabled" || annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
				t.Fatalf("workload must request a native Linkerd proxy")
			}
			if labels := metadata["labels"].(map[string]any); labels["traffic.olares.io/platform-mesh"] != "true" {
				t.Fatal("workload must match the Linkerd control-plane ingress selector")
			}
			opaquePorts, _ := annotations["config.linkerd.io/opaque-ports"].(string)
			if opaquePorts != tc.opaquePorts {
				t.Fatalf("opaque ports = %q, want %q", opaquePorts, tc.opaquePorts)
			}
			if inbound, _ := annotations["config.linkerd.io/default-inbound-policy"].(string); inbound != tc.inbound {
				t.Fatalf("inbound policy = %q, want %q", inbound, tc.inbound)
			}
			for _, key := range []string{"skip-inbound-ports", "skip-outbound-ports", "skip-subnets"} {
				if _, exists := annotations["config.linkerd.io/"+key]; exists {
					t.Fatalf("unexpected interception exclusion %s", key)
				}
			}
			spec := pod["spec"].(map[string]any)
			if spec["serviceAccountName"] != tc.account || spec["hostNetwork"] == true {
				t.Fatal("workload changed identity or uses host networking")
			}
		})
	}
}
