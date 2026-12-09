package utils

import (
	"os"
	"path/filepath"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func TestVaultMeshReadinessRequiresUpdatedNativeProxy(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: frameworkRelease, Name: "vault-server", Generation: 2},
		Spec: appsv1.DeploymentSpec{
			Replicas: ptr.To(int32(1)),
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{vaultMeshReadyAnnotation: "true"}}},
		},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: frameworkRelease, Name: "vault-server-test", Labels: map[string]string{
			"app": "vault-server", "linkerd.io/control-plane-ns": "os-mesh",
		}, Annotations: map[string]string{vaultMeshReadyAnnotation: "true"}},
		Spec: corev1.PodSpec{InitContainers: []corev1.Container{
			{Name: "linkerd-init"}, {Name: "linkerd-proxy", RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways)},
		}},
		Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}},
	}
	for _, stage := range []string{"ready", "old deployment", "scale to zero", "unmeshed", "unready sidecar", "interception excluded"} {
		t.Run(stage, func(t *testing.T) {
			d, p := deployment.DeepCopy(), pod.DeepCopy()
			switch stage {
			case "old deployment":
				d.Status.ObservedGeneration--
			case "scale to zero":
				d.Spec.Replicas = ptr.To(int32(0))
				d.Status = appsv1.DeploymentStatus{ObservedGeneration: d.Generation}
			case "unmeshed":
				p.Spec.InitContainers = nil
			case "unready sidecar":
				p.Status.InitContainerStatuses[0].Ready = false
			case "interception excluded":
				p.Annotations["config.linkerd.io/skip-inbound-ports"] = "3000"
			}
			ready, err := vaultMeshRolloutReady(t.Context(), fake.NewSimpleClientset(d, p))
			if err != nil || ready != (stage == "ready") {
				t.Fatalf("rollout readiness = %t, error = %v", ready, err)
			}
		})
	}
}

func TestVaultMeshWaitAllowsBundlesBeforeStagedRollout(t *testing.T) {
	chart := t.TempDir()
	if err := WaitForVaultMesh(t.Context(), nil, chart); err != nil {
		t.Fatalf("bundle without Vault chart tried to check mesh rollout: %v", err)
	}
	templates := filepath.Join(chart, "templates", "deploy")
	if err := os.MkdirAll(templates, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templates, "vault_server_deploy.yaml"), []byte("linkerd.io/inject: enabled\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := WaitForVaultMesh(t.Context(), nil, chart); err != nil {
		t.Fatalf("legacy Vault chart tried to check staged mesh rollout: %v", err)
	}
}
