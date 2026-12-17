package mesh

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestNativeSidecarProbeIsolation(t *testing.T) {
	always := corev1.ContainerRestartPolicyAlways
	proxy := corev1.Container{Name: LinkerdProxyContainerName, RestartPolicy: &always, ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Port: intstr.FromInt(4191)}}}}
	init := proxy.DeepCopy()
	init.Name = "linkerd-init"
	pod := &corev1.Pod{Spec: corev1.PodSpec{InitContainers: []corev1.Container{*init, proxy}}}
	if !HardenLinkerdProxyAdminProbes(pod) || HardenLinkerdProxyAdminProbes(pod) {
		t.Fatal("native proxy conversion should apply exactly once")
	}
	got := pod.Spec.InitContainers[1]
	if got.ReadinessProbe.Exec == nil || got.ReadinessProbe.Exec.Command[0] != LinkerdAwaitBinary || got.StartupProbe != nil || got.RestartPolicy != &always || pod.Spec.InitContainers[0].ReadinessProbe.HTTPGet == nil {
		t.Fatal("native proxy lifecycle or init container changed")
	}
}
