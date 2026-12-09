package mesh

import (
	"context"
	"fmt"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// CheckServiceEndpoints verifies the mesh and port of every serving endpoint,
// then applies the caller's authorization contract to the bound Pod.
func CheckServiceEndpoints(ctx context.Context, c client.Reader, service *corev1.Service, boundPort corev1.ServicePort, entryPort int32, verify func(*corev1.Pod, int32) error) error {
	ns, serviceName := service.Namespace, service.Name
	if service.UID == "" || !service.DeletionTimestamp.IsZero() || len(service.Spec.Selector) == 0 || service.Spec.Type == corev1.ServiceTypeExternalName {
		return fmt.Errorf("%s/%s requires a live selector-backed Service", ns, serviceName)
	}
	selector := labels.SelectorFromSet(service.Spec.Selector)
	var endpointSlices discoveryv1.EndpointSliceList
	if err := c.List(ctx, &endpointSlices, client.InNamespace(ns), client.MatchingLabels{discoveryv1.LabelServiceName: serviceName}); err != nil {
		return err
	}
	found := false
	for _, sl := range endpointSlices.Items {
		if owner := metav1.GetControllerOf(&sl); owner == nil || owner.Kind != "Service" ||
			owner.Name != service.Name || owner.UID != service.UID {
			return fmt.Errorf("%s/%s has an EndpointSlice with an unexpected owner", ns, serviceName)
		}
		for _, endpoint := range sl.Endpoints {
			if endpoint.Conditions.Ready != nil && !*endpoint.Conditions.Ready {
				continue
			}
			targetPort := InterceptedHTTPPort(sl.Ports, boundPort.Name, entryPort)
			if targetPort == 0 {
				return fmt.Errorf("%s/%s has a serving endpoint without an intercepted HTTP target port", ns, serviceName)
			}
			ref := endpoint.TargetRef
			if endpoint.Conditions.Ready == nil || ref == nil || ref.Kind != "Pod" || ref.UID == "" || (ref.Namespace != "" && ref.Namespace != ns) {
				return fmt.Errorf("%s/%s has an endpoint without a bound Pod", ns, serviceName)
			}
			var pod corev1.Pod
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: ref.Name}, &pod); err != nil {
				return err
			}
			if pod.Labels["linkerd.io/control-plane-ns"] != LinkerdNamespace || pod.Spec.HostNetwork || pod.UID != ref.UID || !selector.Matches(labels.Set(pod.Labels)) || !pod.DeletionTimestamp.IsZero() ||
				CheckHTTPMeshInterception(&pod) != nil || !LinkerdProxyReady(&pod) ||
				!HasHTTPMeshInit(&pod) {
				return fmt.Errorf("%s/%s has a serving endpoint without an enforced Linkerd mesh posture", ns, serviceName)
			}
			if !serviceTargetMatches(boundPort, &pod, targetPort) {
				return fmt.Errorf("%s/%s endpoint port is outside the Service target", ns, serviceName)
			}
			if err := verify(&pod, targetPort); err != nil {
				return fmt.Errorf("%s/%s: %w", ns, serviceName, err)
			}
			if len(endpoint.Addresses) == 0 {
				return fmt.Errorf("%s/%s has a serving endpoint without an address", ns, serviceName)
			}
			for _, address := range endpoint.Addresses {
				if address == "" || (address != pod.Status.PodIP && !slices.Contains(pod.Status.PodIPs, corev1.PodIP{IP: address})) {
					return fmt.Errorf("%s/%s has a serving endpoint address outside its bound Pod", ns, serviceName)
				}
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%s/%s has no ready mesh endpoints", ns, serviceName)
	}
	return nil
}

// A receiver grant uses the Service targetPort. A stale EndpointSlice or
// a reused port name must not make a different listener appear reachable.
func serviceTargetMatches(port corev1.ServicePort, pod *corev1.Pod, target int32) bool {
	dst := port.TargetPort
	if dst == (intstr.IntOrString{}) {
		return target == port.Port
	}
	if dst.Type == intstr.Int {
		return dst.IntVal == target
	}
	return target > 0 && catalog.PodWorkloadTCPPort(pod, dst.StrVal) == target
}

// InterceptedHTTPPort resolves the named TCP endpoint port subject to the workload or entry port contract.
func InterceptedHTTPPort(ports []discoveryv1.EndpointPort, portName string, entryPort int32) int32 {
	for _, port := range ports {
		if ptr.Deref(port.Name, "") != portName || ptr.Deref(port.Protocol, corev1.ProtocolTCP) != corev1.ProtocolTCP || port.Port == nil {
			continue
		}
		if entryPort != 0 {
			if *port.Port == entryPort {
				return entryPort
			}
			return 0
		}
		if catalog.IsWorkloadTCPPort(*port.Port) {
			return *port.Port
		}
		return 0
	}
	return 0
}
