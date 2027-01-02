package integrationtoken

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestInjectOwnsMountPathAndIsIdempotent(t *testing.T) {
	pod := &corev1.Pod{Spec: corev1.PodSpec{
		Volumes: []corev1.Volume{{Name: "data"}, {Name: volumeName}},
		Containers: []corev1.Container{
			{Name: "app", VolumeMounts: []corev1.VolumeMount{{Name: "data", MountPath: "/data"}, {Name: "data", MountPath: MountPath}}},
			{Name: "worker"},
		},
	}}
	for range 2 {
		Inject(pod)
		require.Len(t, pod.Spec.Volumes, 2)
		token := pod.Spec.Volumes[1].Projected.Sources[0].ServiceAccountToken
		require.Equal(t, "olares-integration", token.Audience)
		require.Equal(t, int64(600), *token.ExpirationSeconds)
		mount := corev1.VolumeMount{Name: volumeName, MountPath: MountPath, ReadOnly: true}
		require.Equal(t, []corev1.VolumeMount{{Name: "data", MountPath: "/data"}, mount}, pod.Spec.Containers[0].VolumeMounts)
		require.Equal(t, []corev1.VolumeMount{mount}, pod.Spec.Containers[1].VolumeMounts)
	}
}
