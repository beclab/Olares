package upgrade

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestDeviceUserServiceNetworkPolicies(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is required to render the device chart")
	}
	chart := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(chart, "templates"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("apiVersion: v2\nname: device\nversion: 0.1.0\n"), 0600))
	manifest, err := os.ReadFile("../../../framework/device/.olares/config/cluster/deploy/device_deploy.yaml")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(chart, "templates/device.yaml"), manifest, 0600))

	for _, mode := range []string{"install", "upgrade"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"template", "device", chart, "--namespace", "os-framework"}
			if mode == "upgrade" {
				args = append(args, "--is-upgrade")
			}
			out, err := exec.Command(helm, args...).Output()
			require.NoError(t, err)
			docs := yaml.NewDecoder(bytes.NewReader(out))
			ports := map[string]int{"device": 8080, "authelia-backend": 9091}
			for {
				var doc struct {
					APIVersion string `yaml:"apiVersion"`
					Kind       string
					Metadata   struct {
						Name, Namespace string
						Labels          map[string]string
						Annotations     map[string]string
					}
					Spec map[string]any
				}
				err := docs.Decode(&doc)
				if err == io.EOF {
					break
				}
				require.NoError(t, err)
				if doc.Kind != "NetworkPolicy" {
					continue
				}
				target := strings.TrimPrefix(doc.Metadata.Name, "allow-user-service-to-")
				port, ok := ports[target]
				require.True(t, ok, "unexpected or duplicate policy %s", doc.Metadata.Name)
				delete(ports, target)
				require.Equal(t, "allow-user-service-to-"+target, doc.Metadata.Name)
				require.Equal(t, "networking.k8s.io/v1", doc.APIVersion)
				require.Equal(t, "os-framework", doc.Metadata.Namespace)
				require.Equal(t, map[string]string{
					"helm.sh/hook":               "pre-install,pre-upgrade",
					"helm.sh/hook-weight":        "-10",
					"helm.sh/hook-delete-policy": "before-hook-creation",
					"helm.sh/resource-policy":    "keep",
				}, doc.Metadata.Annotations)
				require.Equal(t, map[string]string{
					"app.kubernetes.io/managed-by": "app-service",
					"app.kubernetes.io/component":  "route-control",
				}, doc.Metadata.Labels)
				// Both selectors must be on one peer. Separate peers would allow
				// every Pod in user-space or matching Pods in other namespaces.
				var want map[string]any
				require.NoError(t, yaml.Unmarshal([]byte(fmt.Sprintf(`
podSelector:
  matchLabels: {app: %s}
policyTypes: [Ingress]
ingress:
  - from:
      - namespaceSelector:
          matchLabels: {bytetrade.io/ns-type: user-space}
        podSelector:
          matchLabels: {app: olares-app, io.bytetrade.app: "true"}
    ports: [{protocol: TCP, port: %d}]
`, target, port)), &want))
				require.Equal(t, want, doc.Spec)
			}
			require.Empty(t, ports, "missing policies")
		})
	}
}
