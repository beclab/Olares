package bluetoothaudio

import (
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

const (
	EnabledNodeLabel  = "app.bytetrade.io/bluetooth-audio"
	EnabledNodeValue  = "enabled"
	BlueZProxyName    = "bluez-dbus-proxy"
	SystemBusPath     = "/run/dbus/system_bus_socket"
	unscopedBlueZTalk = "--talk=org.bluez"
)

// HasUnscopedBlueZProxy recognizes both forms of the managed sidecar command
// used by existing Workloads templates. A sidecar without the host bus is
// not the legacy raw BlueZ path.
func HasUnscopedBlueZProxy(spec *corev1.PodSpec) bool {
	hostBus := make(map[string]bool)
	for _, volume := range spec.Volumes {
		if volume.HostPath != nil && volume.HostPath.Path == SystemBusPath {
			hostBus[volume.Name] = true
		}
	}
	for _, container := range spec.Containers {
		if container.Name != BlueZProxyName {
			continue
		}
		if !slices.ContainsFunc(container.VolumeMounts, func(mount corev1.VolumeMount) bool {
			return hostBus[mount.Name] && mount.MountPath == SystemBusPath
		}) {
			continue
		}
		for _, arg := range container.Args {
			if slices.Contains(strings.Fields(arg), unscopedBlueZTalk) {
				return true
			}
		}
	}
	return false
}
