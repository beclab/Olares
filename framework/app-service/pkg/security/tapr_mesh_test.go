package security

import (
	"reflect"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestTAPRMeshEgressMatchesOnlyEnrolledService(t *testing.T) {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "os-platform", Name: "middleware-service"},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.2.3",
			Selector: map[string]string{"app": "tapr-middleware", "traffic.olares.io/tapr-http-mesh": "required"},
			Ports:    []corev1.ServicePort{{Protocol: corev1.ProtocolTCP, Port: 80, TargetPort: intstr.FromInt32(9080)}},
		},
	}
	key := types.NamespacedName{Namespace: service.Namespace, Name: service.Name}
	if !slices.Contains(SystemServerDependencyServices(), key) || !slices.Contains(PlatformTrafficServices("os-framework"), key) {
		t.Fatal("the service must be read by both caller policy writers")
	}
	want := []netv1.NetworkPolicyEgressRule{
		{To: []netv1.NetworkPolicyPeer{platformPeer("os-platform", map[string]string{
			"app": "tapr-middleware", "traffic.olares.io/tapr-http-mesh": "required", platformMeshControlPlaneLabel: "os-mesh",
		})}, Ports: []netv1.NetworkPolicyPort{tcpPort(4143)}},
		{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "10.96.2.3/32"}}}, Ports: []netv1.NetworkPolicyPort{tcpPort(80)}},
	}
	services := map[types.NamespacedName]*corev1.Service{key: service}
	for _, mutated := range []bool{false, true} {
		if mutated {
			delete(service.Spec.Selector, "traffic.olares.io/tapr-http-mesh")
			want = nil
		}
		var found bool
		for _, policy := range BuildPlatformTrafficPolicies("os-framework", services) {
			if policy.Name == "olares-platform-tapr-http-egress" {
				found = true
				if len(policy.Spec.Egress) != len(want) || len(want) > 0 && !reflect.DeepEqual(policy.Spec.Egress, want) ||
					!reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, map[string]string{"tier": "app-service", platformMeshControlPlaneLabel: "os-mesh"}) {
					t.Fatalf("unexpected app-service egress policy: %+v", policy.Spec)
				}
			}
		}
		if !found {
			t.Fatal("app-service egress policy missing")
		}
		if rules := SystemServerDependencyEgressRules(services); len(rules) != len(want) ||
			len(want) > 0 && !reflect.DeepEqual(rules, want) {
			t.Fatalf("unexpected system-server egress rules: %+v", rules)
		}
	}
}
