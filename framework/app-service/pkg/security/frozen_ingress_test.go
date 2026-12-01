package security

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestFrozenLLDAPIngressSurvivesHTTPConvergence(t *testing.T) {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: lldapServiceKey.Namespace, Name: lldapServiceKey.Name},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.233.7.245",
			Selector: map[string]string{"app": "lldap"},
			Ports: []corev1.ServicePort{
				{Port: 17170, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt32(17170)},
				{Port: 17171, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt32(17171)},
			},
		},
	}
	for _, changed := range []bool{false, true} {
		if changed {
			service.Spec.Ports[1].TargetPort = intstr.FromInt32(17172)
		}
		found := 0
		for _, policy := range BuildPlatformTrafficPolicies(service.Namespace, map[types.NamespacedName]*corev1.Service{lldapServiceKey: service}) {
			switch policy.Name {
			case "olares-platform-authelia-lldap-token-ingress", lldapExistingCallersIngress:
			default:
				continue
			}
			found++
			RestrictPlatformHTTPIngress(&policy)
			if len(policy.Spec.Ingress) == 0 || !IsTrafficGroupManagedNP(&policy) {
				t.Fatalf("lost LLDAP policy %s", policy.Name)
			}
			for _, rule := range policy.Spec.Ingress {
				if len(rule.Ports) != 1 || rule.Ports[0].Port == nil ||
					(rule.Ports[0].Port.IntVal != 17170 && (changed || rule.Ports[0].Port.IntVal != 17171)) {
					t.Fatalf("unexpected LLDAP ports: %v", rule.Ports)
				}
				for _, peer := range rule.From {
					if peer.NamespaceSelector == nil || peer.PodSelector == nil || len(peer.PodSelector.MatchLabels) == 0 {
						t.Fatalf("unscoped LLDAP caller: %+v", peer)
					}
				}
			}
		}
		if found != 2 {
			t.Fatalf("observed %d frozen LLDAP policies", found)
		}
	}
}

func TestHeadscaleBootstrapOnlyAllowsScheduledTailscaleHost(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "os-network", Labels: map[string]string{"app": "tailscale"}},
		Spec:       corev1.PodSpec{NodeName: "node-1", HostNetwork: true, ServiceAccountName: "tailscale"},
		Status:     corev1.PodStatus{HostIP: "192.0.2.1"},
	}
	other := *pod.DeepCopy()
	other.Spec.ServiceAccountName = "default"
	other.Status.HostIP = "192.0.2.2"
	policy := HeadscaleHostIngress([]corev1.Pod{pod, other})
	RestrictPlatformHTTPIngress(&policy)
	want := []netv1.NetworkPolicyIngressRule{{
		From:  []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "192.0.2.1/32"}}},
		Ports: []netv1.NetworkPolicyPort{tcpPort(8000), tcpPort(8443)},
	}}
	if !reflect.DeepEqual(policy.Spec.Ingress, want) ||
		!reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, map[string]string{"app": "headscale"}) ||
		len(HeadscaleHostIngress([]corev1.Pod{other}).Spec.Ingress) != 0 {
		t.Fatalf("unexpected Headscale bootstrap scope: %+v", policy.Spec)
	}
}
