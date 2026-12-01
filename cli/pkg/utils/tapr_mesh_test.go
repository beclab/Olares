package utils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

func TestTAPRChartStagesLinkerdPoliciesBeforeStartingTheOperator(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "tapr", Version: "0.1.0", APIVersion: chart.APIVersionV2}}
	for _, file := range []string{"middleware_deploy.yaml", "middleware_http_mesh.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "platform", "tapr", ".olares", "config", "cluster", "deploy", file))
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + file, Data: data})
	}
	for _, phase := range []struct {
		value    string
		replicas string
	}{
		{"", "1"},
		{"prepare", "0"},
		{"enabled", "1"},
	} {
		t.Run(phase.value, func(t *testing.T) {
			vals, err := chartutil.ToRenderValues(c, map[string]interface{}{"rootPath": "/olares", "taprHTTPMesh": phase.value},
				chartutil.ReleaseOptions{Name: "os-platform", Namespace: "os-platform"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			rendered, err := engine.Render(c, vals)
			if err != nil {
				t.Fatal(err)
			}
			deploy := rendered["tapr/templates/middleware_deploy.yaml"]
			policy := rendered["tapr/templates/middleware_http_mesh.yaml"]
			if !strings.Contains(deploy, "replicas: "+phase.replicas) ||
				strings.Contains(deploy, "traffic.olares.io/mtls-mode: Required") != (phase.value != "") {
				t.Fatal("wrong deployment mode")
			}
			if phase.value == "" {
				if strings.TrimSpace(policy) != "" {
					t.Fatal("existing installations implicitly entered the new mesh profile")
				}
				return
			}
			policyChecks := []string{"targetPort: 9080", "value: /middleware/v1/request/info", "name: os-internal", "accessPolicy: deny"}
			for i, check := range policyChecks {
				renderedFile := policy
				if i == 0 {
					renderedFile = deploy
				}
				if !strings.Contains(renderedFile, check) {
					t.Fatalf("TAPR chart lacks %q", check)
				}
			}
			if !strings.Contains(policy, "- port: 4143") || strings.Contains(policy, "- port: 9080") {
				t.Fatal("TAPR NetworkPolicy must admit only the inbound proxy port")
			}
		})
	}
}

func TestReadyTAPRProxyRequiresInjectedNativeSidecar(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Labels: map[string]string{
				"traffic.olares.io/tapr-http-mesh": "required", "linkerd.io/control-plane-ns": "os-mesh",
			},
			Annotations: map[string]string{"config.linkerd.io/default-inbound-policy": "deny"},
		},
	}
	if readyTAPRProxy(pod) {
		t.Fatal("labels and annotations alone must not pass the TAPR rollout")
	}
	pod.Spec.InitContainers = []corev1.Container{
		{Name: "linkerd-init"},
		{Name: "linkerd-proxy", RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways)},
	}
	pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}
	if !readyTAPRProxy(pod) {
		t.Fatal("the enrolled, ready native sidecar should pass")
	}
	pod.Spec.HostNetwork = true
	if readyTAPRProxy(pod) {
		t.Fatal("hostNetwork TAPR must not pass")
	}
}
