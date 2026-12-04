package hostruntime

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestLegacyBluetoothProxyInterlock(t *testing.T) {
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{
			Volumes: []corev1.Volume{{
				Name: "system-bus", VolumeSource: corev1.VolumeSource{
					HostPath: &corev1.HostPathVolumeSource{Path: "/run/dbus/system_bus_socket"},
				},
			}},
			Containers: []corev1.Container{{
				Name: "bluez-dbus-proxy",
				Args: []string{"exec xdg-dbus-proxy --filter --talk=org.bluez --talk=org.freedesktop.DBus"},
				VolumeMounts: []corev1.VolumeMount{{
					Name: "system-bus", MountPath: "/run/dbus/system_bus_socket",
				}},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if !legacyBlueZPod(pod) {
		t.Fatal("legacy transport could bypass scoped routing")
	}
	pod.Status.Phase = corev1.PodSucceeded
	if legacyBlueZPod(pod) {
		t.Fatal("ended Pod should not block audio inventory")
	}
	pod.Status.Phase = corev1.PodRunning
	pod.Spec.Containers[0].Args[0] = "exec xdg-dbus-proxy --filter --call=org.bluez=org.bluez.Device1.Connect"
	if legacyBlueZPod(pod) {
		t.Fatal("device control-only proxy should not block audio")
	}
	pod.Spec.Containers[0].Args[0] = "exec xdg-dbus-proxy --filter --talk=org.bluez"
	pod.Spec.Volumes = nil
	if legacyBlueZPod(pod) {
		t.Fatal("proxy without the host system bus should not block audio")
	}
}
