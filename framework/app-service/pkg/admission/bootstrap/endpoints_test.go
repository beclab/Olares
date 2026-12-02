package bootstrap

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func readyEndpoint() *discoveryv1.EndpointSlice {
	return &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "admission", Namespace: "os-framework", Labels: map[string]string{discoveryv1.LabelServiceName: "app-admission"}}, AddressType: discoveryv1.AddressTypeIPv4, Ports: []discoveryv1.EndpointPort{{Port: ptr.To(int32(8433)), Protocol: ptr.To(corev1.ProtocolTCP)}}, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.2"}, Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)}}}}
}
func TestEndpointBarrierOnlyAcceptsReadyAdmissionEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*discoveryv1.EndpointSlice)
		ready  bool
	}{
		{"ready", func(*discoveryv1.EndpointSlice) {}, true},
		{"old service", func(s *discoveryv1.EndpointSlice) { s.Labels[discoveryv1.LabelServiceName] = "app-service" }, false},
		{"not ready", func(s *discoveryv1.EndpointSlice) { s.Endpoints[0].Conditions.Ready = ptr.To(false) }, false},
		{"terminating", func(s *discoveryv1.EndpointSlice) { s.Endpoints[0].Conditions.Terminating = ptr.To(true) }, false},
		{"missing addresses", func(s *discoveryv1.EndpointSlice) { s.Endpoints[0].Addresses = nil }, false},
		{"wrong port", func(s *discoveryv1.EndpointSlice) { s.Ports[0].Port = ptr.To(int32(6755)) }, false},
		{"wrong protocol", func(s *discoveryv1.EndpointSlice) { s.Ports[0].Protocol = ptr.To(corev1.ProtocolUDP) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			slice := readyEndpoint()
			tc.mutate(slice)
			kube := fake.NewSimpleClientset(slice)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			err := WaitForServiceEndpoints(ctx, kube, "os-framework", "app-admission", 8433)
			if tc.ready && err != nil {
				t.Fatal(err)
			}
			if !tc.ready && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("barrier did not time out: %v", err)
			}
			for _, action := range kube.Actions() {
				if action.GetVerb() != "list" || action.GetResource().Resource != "endpointslices" {
					t.Fatalf("endpoint barrier accessed unexpected resource: %+v", action)
				}
			}
		})
	}
}
func TestEndpointBarrierWaitsWhenNoEndpointExists(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WaitForServiceEndpoints(ctx, fake.NewSimpleClientset(), "os-framework", "app-admission", 8433); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation ignored: %v", err)
	}
}
