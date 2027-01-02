// Package integrationtoken mounts the short-lived ServiceAccount token that an
// application presents when it asks the integration service for saved credentials.
package integrationtoken

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

const (
	volumeName = "olares-integration-token"
	audience   = "olares-integration"

	// MountPath is part of the contract with applications.
	MountPath = "/var/run/secrets/olares-integration"
)

// Inject mounts the token into every container. The platform owns MountPath,
// so a mount the chart placed there is replaced. Init containers are skipped.
func Inject(pod *corev1.Pod) {
	volumes := pod.Spec.Volumes[:0:0]
	for _, v := range pod.Spec.Volumes {
		if v.Name != volumeName {
			volumes = append(volumes, v)
		}
	}
	pod.Spec.Volumes = append(volumes, corev1.Volume{
		Name: volumeName,
		VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
			Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
				Audience: audience, ExpirationSeconds: ptr.To(int64(600)), Path: "token",
			}}},
		}},
	})
	for i := range pod.Spec.Containers {
		c := &pod.Spec.Containers[i]
		mounts := c.VolumeMounts[:0:0]
		for _, m := range c.VolumeMounts {
			if m.Name != volumeName && m.MountPath != MountPath {
				mounts = append(mounts, m)
			}
		}
		c.VolumeMounts = append(mounts, corev1.VolumeMount{Name: volumeName, MountPath: MountPath, ReadOnly: true})
	}
}

// Mounted reports whether the pod already carries the token.
func Mounted(pod *corev1.Pod) bool {
	for _, v := range pod.Spec.Volumes {
		if v.Name == volumeName {
			return true
		}
	}
	return false
}
