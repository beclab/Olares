package security

import (
	"testing"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

func TestHTTPMeshNetworkPolicyTransport(t *testing.T) {
	policy := HTTPMeshNetworkPolicy("apps", nil)
	spec := policy.Spec
	if policy.Namespace != "apps" || policy.Name != HTTPMeshNetworkPolicyName ||
		len(spec.PolicyTypes) != 2 || spec.PolicyTypes[0] != netv1.PolicyTypeIngress ||
		spec.PolicyTypes[1] != netv1.PolicyTypeEgress || len(spec.PodSelector.MatchLabels) != 0 || len(spec.PodSelector.MatchExpressions) != 0 {
		t.Fatalf("policy does not isolate the namespace in both directions: %+v", spec)
	}
	if len(spec.Ingress) != 1 || len(spec.Egress) != 4 {
		t.Fatalf("unexpected transport and bootstrap rules: %+v", spec)
	}
	for _, leg := range []struct {
		peers []netv1.NetworkPolicyPeer
		ports []netv1.NetworkPolicyPort
	}{{spec.Ingress[0].From, spec.Ingress[0].Ports}, {spec.Egress[0].To, spec.Egress[0].Ports}} {
		if len(leg.peers) != 1 || leg.peers[0].NamespaceSelector == nil || len(leg.ports) != 1 ||
			leg.ports[0].Port.IntValue() != 4143 || *leg.ports[0].Protocol != "TCP" {
			t.Fatalf("business transport must use only the Linkerd inbound port: %+v", leg)
		}
		peer, err := metav1.LabelSelectorAsSelector(leg.peers[0].PodSelector)
		if err != nil || !peer.Matches(labels.Set{"linkerd.io/control-plane-ns": MeshControlPlaneNamespace}) ||
			peer.Matches(labels.Set{}) || peer.Matches(labels.Set{"linkerd.io/control-plane-ns": "other"}) {
			t.Fatalf("unexpected Linkerd peer selector: %v (%v)", peer, err)
		}
	}
	for i, want := range [][]int{{53, 53}, {8080}, {8086, 8090}} {
		rule := spec.Egress[i+1]
		if len(rule.To) == 0 || len(rule.Ports) != len(want) {
			t.Fatalf("unscoped or missing bootstrap grant: %+v", rule)
		}
		for j, port := range rule.Ports {
			if port.Port.IntValue() != want[j] {
				t.Fatalf("bootstrap port = %v, want %d", port.Port, want[j])
			}
		}
	}
}
