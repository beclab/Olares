package utils

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestNetworkBootstrapAPITargets(t *testing.T) {
	service := &corev1.Service{Spec: corev1.ServiceSpec{
		Type:       corev1.ServiceTypeClusterIP,
		ClusterIP:  "10.43.0.1",
		ClusterIPs: []string{"10.43.0.1", "fd00::1"},
		Ports:      []corev1.ServicePort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 443}},
	}}
	endpoints := &corev1.Endpoints{Subsets: []corev1.EndpointSubset{{
		Addresses:         []corev1.EndpointAddress{{IP: "192.0.2.10"}, {IP: "192.0.2.10"}, {IP: "bad"}},
		NotReadyAddresses: []corev1.EndpointAddress{{IP: "192.0.2.11"}},
		Ports:             []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 6443}},
	}}}
	targets, err := networkBootstrapAPITargets(service, endpoints)
	want := []map[string]any{
		{"cidr": "10.43.0.1/32", "port": int32(443)},
		{"cidr": "192.0.2.10/32", "port": int32(6443)},
		{"cidr": "fd00::1/128", "port": int32(443)},
	}
	if err != nil || !reflect.DeepEqual(targets, want) {
		t.Fatalf("API destinations = %v, %v; want %v", targets, err, want)
	}
	endpoints.Subsets[0].Addresses = nil
	if _, err := networkBootstrapAPITargets(service, endpoints); err == nil {
		t.Fatal("configured certificate Job egress without a ready control plane")
	}
}
