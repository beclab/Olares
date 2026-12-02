package bootstrap

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

// WaitForServiceEndpoints is a read-only startup barrier for app-service.
// app-admission marks its endpoints ready only after initial registration succeeds.
func WaitForServiceEndpoints(ctx context.Context, kube kubernetes.Interface, namespace, service string, port int32) error {
	var lastErr error
	err := wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		slices, err := kube.DiscoveryV1().EndpointSlices(namespace).List(ctx, metav1.ListOptions{LabelSelector: discoveryv1.LabelServiceName + "=" + service})
		if err != nil {
			lastErr = err
			return false, nil
		}
		lastErr = nil
		for _, slice := range slices.Items {
			for _, p := range slice.Ports {
				if p.Port == nil || *p.Port != port || (p.Protocol != nil && *p.Protocol != corev1.ProtocolTCP) {
					continue
				}
				for _, ep := range slice.Endpoints {
					if len(ep.Addresses) > 0 && ep.Conditions.Ready != nil && *ep.Conditions.Ready && (ep.Conditions.Terminating == nil || !*ep.Conditions.Terminating) {
						return true, nil
					}
				}
			}
		}
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("wait for %s/%s endpoints on port %d: %w (last API error: %v)", namespace, service, port, err, lastErr)
	}
	return nil
}
