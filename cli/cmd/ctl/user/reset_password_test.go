package user

import (
	corev1 "k8s.io/api/core/v1"
	"testing"
)

func TestResetServiceAuthority(t *testing.T) {
	http := corev1.ServicePort{Name: "server", Protocol: corev1.ProtocolTCP, Port: 8090}
	other := corev1.ServicePort{Name: "metrics", Protocol: corev1.ProtocolTCP, Port: 9090}
	udp := http
	udp.Protocol = corev1.ProtocolUDP
	for _, tc := range []struct {
		ip    string
		ports []corev1.ServicePort
		want  string
	}{
		{"10.0.0.8", []corev1.ServicePort{other, http}, "10.0.0.8:8090"},
		{"fd00::8", []corev1.ServicePort{http}, "[fd00::8]:8090"},
		{"None", []corev1.ServicePort{http}, ""},
		{"10.0.0.8", nil, ""},
		{"10.0.0.8", []corev1.ServicePort{other}, ""},
		{"10.0.0.8", []corev1.ServicePort{udp}, ""},
	} {
		svc := &corev1.Service{Spec: corev1.ServiceSpec{ClusterIP: tc.ip, Ports: tc.ports}}
		got, err := resetServiceAuthority(svc)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("ip=%s ports=%v: got %q, %v", tc.ip, tc.ports, got, err)
		}
	}
}
