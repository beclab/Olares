package mesh

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
)

const (
	// HTTPMeshWaveAnnotation selects progressive namespace waves for full HTTP mesh.
	// 0 = off (legacy mesh-in only), 1 = gateway/mesh, 2 = os-*, 3 = user-space, 4 = all app HTTP.
	HTTPMeshWaveAnnotation = "traffic.olares.io/http-mesh-wave"
	// LinkerdOpaquePortsAnnotation skips non-HTTP ports from protocol detection.
	LinkerdOpaquePortsAnnotation = "config.linkerd.io/opaque-ports"
	// LinkerdDefaultInboundPolicyAnnotation is the Linkerd-native inbound authz default.
	LinkerdDefaultInboundPolicyAnnotation = "config.linkerd.io/default-inbound-policy"
	// LinkerdServerTLSModeAnnotation is an operational label mirroring DesiredMTLSMode
	// (Linkerd enforcement uses default-inbound-policy / Server CRs, not this key alone).
	LinkerdServerTLSModeAnnotation = "traffic.olares.io/mtls-mode"

	LinkerdSkipInboundPortsAnnotation  = "config.linkerd.io/skip-inbound-ports"
	LinkerdSkipOutboundPortsAnnotation = "config.linkerd.io/skip-outbound-ports"
	LinkerdSkipSubnetsAnnotation       = "config.linkerd.io/skip-subnets"
	LinkerdProxyContainer              = "linkerd-proxy"
	LinkerdProxyInboundPolicyEnv       = "LINKERD2_PROXY_INBOUND_DEFAULT_POLICY"

	MTLSModePermissive = "Permissive"
	MTLSModeRequired   = "Required"

	// Linkerd inbound policy values (proxy API).
	InboundPolicyAllUnauthenticated   = "all-unauthenticated"
	InboundPolicyClusterAuthenticated = "cluster-authenticated"
)

// ParseHTTPMeshWave reads wave from annotation or runtime config string (default 0).
func ParseHTTPMeshWave(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	if n > 4 {
		return 4
	}
	return n
}

// NamespaceWaveEligible reports whether ns is included in the current HTTP mesh wave.
func NamespaceWaveEligible(namespace string, wave int) bool {
	if wave <= 0 {
		return false
	}
	group := security.InferTrafficGroup(namespace)
	switch wave {
	case 1:
		return group == security.TrafficGroupGateway || group == security.TrafficGroupMesh ||
			group == security.TrafficGroupL4
	case 2:
		return group == security.TrafficGroupGateway || group == security.TrafficGroupMesh ||
			group == security.TrafficGroupL4 ||
			group == security.TrafficGroupOSFramework || group == security.TrafficGroupOSSystem
	case 3:
		return group != security.TrafficGroupApp
	default: // 4+
		return true
	}
}

// DesiredMTLSMode returns Permissive for early waves and Required for full wave.
func DesiredMTLSMode(wave int) string {
	if wave >= 4 {
		return MTLSModeRequired
	}
	if wave >= 1 {
		return MTLSModePermissive
	}
	return ""
}

// DesiredInboundPolicy returns the Linkerd default-inbound-policy for the wave.
// Waves 1–3 phase in injection. Wave 4 requires cluster mesh identity
// for inbound HTTP.
func DesiredInboundPolicy(wave int) string {
	if wave >= 4 {
		return InboundPolicyClusterAuthenticated
	}
	if wave >= 1 {
		return InboundPolicyAllUnauthenticated
	}
	return ""
}

// ShouldInjectHTTPMesh combines legacy mesh-in with full-HTTP wave eligibility.
// Product steady state requires HTTP mTLS: inject=disabled does not skip wave
// =4. Use opaque-ports for non-HTTP TCP instead of opting out of the mesh.
func ShouldInjectHTTPMesh(injectMeshIn bool, namespace string, wave int, pod *corev1.Pod) bool {
	_ = pod
	if injectMeshIn {
		return true
	}
	return NamespaceWaveEligible(namespace, wave)
}

// AnnotatePodForHTTPMesh sets inject, Linkerd inbound policy, and optional opaque ports.
func AnnotatePodForHTTPMesh(pod *corev1.Pod, enable bool, wave int, opaquePorts string) {
	if pod == nil || !enable {
		return
	}
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	pod.Annotations[LinkerdInjectAnnotation] = LinkerdInjectEnabled
	if mode := DesiredMTLSMode(wave); mode != "" {
		pod.Annotations[LinkerdServerTLSModeAnnotation] = mode
	}
	if policy := DesiredInboundPolicy(wave); policy != "" {
		pod.Annotations[LinkerdDefaultInboundPolicyAnnotation] = policy
	}
	if opaquePorts != "" {
		pod.Annotations[LinkerdOpaquePortsAnnotation] = opaquePorts
	}
}

const InterceptionExclusionsError = "HTTP mesh forbids host networking and Linkerd interception exclusions"

// CheckHTTPMeshInterception validates the Pod settings required for HTTP mesh.
func CheckHTTPMeshInterception(pod *corev1.Pod) error {
	if pod.Spec.HostNetwork || pod.Annotations[LinkerdSkipInboundPortsAnnotation] != "" ||
		pod.Annotations[LinkerdSkipOutboundPortsAnnotation] != "" || pod.Annotations[LinkerdSkipSubnetsAnnotation] != "" {
		return errors.New(InterceptionExclusionsError)
	}
	for _, containers := range [][]corev1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for _, container := range containers {
			for _, port := range container.Ports {
				if port.HostPort != 0 {
					return fmt.Errorf("HTTP mesh forbids exposing container %s through hostPort", container.Name)
				}
			}
		}
	}
	return nil
}

// HasHTTPMeshInit checks the interception configuration of a live Pod.
// Init configuration is applied at Pod creation.
func HasHTTPMeshInit(pod *corev1.Pod) bool {
	return hasHTTPMeshInit(pod)
}

func hasHTTPMeshInit(pod *corev1.Pod, nativeInboundPorts ...string) bool {
	for _, container := range pod.Spec.InitContainers {
		if container.Name != "linkerd-init" {
			continue
		}
		for i, arg := range container.Args {
			flag, ports, hasValue := strings.Cut(arg, "=")
			if flag != "--inbound-ports-to-ignore" && flag != "--outbound-ports-to-ignore" && flag != "--subnets-to-ignore" {
				continue
			}
			if !hasValue {
				if i+1 >= len(container.Args) {
					return false
				}
				ports = container.Args[i+1]
			}
			for _, port := range strings.Split(ports, ",") {
				port = strings.TrimSpace(port)
				if flag == "--inbound-ports-to-ignore" && slices.Contains(nativeInboundPorts, port) {
					continue
				}
				switch port {
				case "":
				case "3389", "4190", "4191":
					if flag != "--inbound-ports-to-ignore" {
						return false
					}
				default:
					return false
				}
			}
		}
		return true
	}
	return false
}

// LinkerdProxy returns the regular or restartable-init proxy from the Pod spec.
func LinkerdProxy(pod *corev1.Pod) *corev1.Container {
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == LinkerdProxyContainer {
			return &pod.Spec.Containers[i]
		}
	}
	for i := range pod.Spec.InitContainers {
		container := &pod.Spec.InitContainers[i]
		if container.Name == LinkerdProxyContainer && container.RestartPolicy != nil &&
			*container.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			return container
		}
	}
	return nil
}

// LinkerdProxyReady checks the status of the proxy in its actual container class.
func LinkerdProxyReady(pod *corev1.Pod) bool {
	proxy := LinkerdProxy(pod)
	if proxy == nil {
		return false
	}
	statuses := pod.Status.ContainerStatuses
	if proxy.RestartPolicy != nil && *proxy.RestartPolicy == corev1.ContainerRestartPolicyAlways {
		statuses = pod.Status.InitContainerStatuses
	}
	for _, status := range statuses {
		if status.Name == LinkerdProxyContainer && status.Ready {
			return true
		}
	}
	return false
}

// ProxyHasInboundPolicy checks the configuration delivered to the running proxy.
func ProxyHasInboundPolicy(pod *corev1.Pod, policy string) bool {
	proxy := LinkerdProxy(pod)
	if proxy == nil {
		return false
	}
	for _, env := range proxy.Env {
		if env.Name == LinkerdProxyInboundPolicyEnv {
			return env.ValueFrom == nil && env.Value == policy
		}
	}
	return false
}

// ConfigurePodHTTPMesh applies the mesh posture before any sandbox admission
// return, including pods that do not need a legacy application sidecar.
func ConfigurePodHTTPMesh(pod *corev1.Pod, namespace string, wave int, opaquePorts string, eligible, injectMeshIn bool) (bool, error) {
	return ConfigurePodHTTPMeshWithInbound(pod, namespace, wave, opaquePorts, eligible, injectMeshIn, "")
}

// ConfigurePodHTTPMeshWithInbound applies a policy selected by platform-owned enrollment.
func ConfigurePodHTTPMeshWithInbound(pod *corev1.Pod, namespace string, wave int, opaquePorts string, eligible, injectMeshIn bool, inbound string) (bool, error) {
	// An explicitly enrolled system workload must retain the required posture
	// even while other workloads are still in a permissive rollout wave.
	if pod.Annotations[LinkerdServerTLSModeAnnotation] == MTLSModeRequired && wave < 4 {
		wave = 4
	}
	if inbound != "" {
		wave = max(wave, 4)
	} else if !eligible || !ShouldInjectHTTPMesh(injectMeshIn, namespace, wave, pod) {
		return false, nil
	}
	if err := CheckHTTPMeshInterception(pod); err != nil {
		return false, err
	}
	if inbound == "" && pod.Annotations[LinkerdServerTLSModeAnnotation] == MTLSModeRequired &&
		pod.Annotations[LinkerdDefaultInboundPolicyAnnotation] == "deny" {
		inbound = "deny"
	}
	AnnotatePodForHTTPMesh(pod, true, wave, opaquePorts)
	if inbound != "" {
		pod.Annotations[LinkerdDefaultInboundPolicyAnnotation] = inbound
	}
	// The injector may have run first when the Pod or namespace was already opted in.
	if proxy := LinkerdProxy(pod); proxy != nil {
		for i := range proxy.Env {
			if proxy.Env[i].Name == LinkerdProxyInboundPolicyEnv {
				proxy.Env[i].Value = pod.Annotations[LinkerdDefaultInboundPolicyAnnotation]
				proxy.Env[i].ValueFrom = nil
			}
		}
	}
	return true, nil
}
