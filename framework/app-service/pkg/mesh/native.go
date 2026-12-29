package mesh

import core "k8s.io/api/core/v1"

const NativeSidecarAnnotation = "config.linkerd.io/proxy-enable-native-sidecar"

// Sidecar distinguishes a single restartable init container from a legacy
// proxy, a one-shot init container, and ambiguous duplicate names.
func Sidecar(spec *core.PodSpec, name string) (present, native bool) {
	for i := range spec.Containers {
		if spec.Containers[i].Name == name {
			return true, false
		}
	}
	for i := range spec.InitContainers {
		c := &spec.InitContainers[i]
		if c.Name != name {
			continue
		}
		if present {
			return true, false
		}
		present = true
		native = c.RestartPolicy != nil && *c.RestartPolicy == core.ContainerRestartPolicyAlways
	}
	return
}
