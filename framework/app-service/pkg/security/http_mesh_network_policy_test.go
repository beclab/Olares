package security

import (
	"testing"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

func TestHTTPMeshNetworkPolicyTransport(t *testing.T) {
	policy := HTTPMeshNetworkPolicy("apps")
	spec := policy.Spec
	if policy.Namespace != "apps" || policy.Name != HTTPMeshNetworkPolicyName ||
		len(spec.PolicyTypes) != 1 || spec.PolicyTypes[0] != netv1.PolicyTypeIngress ||
		len(spec.PodSelector.MatchLabels) != 0 || len(spec.PodSelector.MatchExpressions) != 0 {
		t.Fatalf("policy must isolate only ingress: %+v", spec)
	}
	if len(spec.Ingress) != 1 || len(spec.Egress) != 0 {
		t.Fatalf("unexpected ingress or added egress restriction: %+v", spec)
	}
	rule := spec.Ingress[0]
	if len(rule.From) != 1 || rule.From[0].NamespaceSelector == nil || len(rule.Ports) != 1 ||
		rule.Ports[0].Port.IntValue() != 4143 || *rule.Ports[0].Protocol != "TCP" {
		t.Fatalf("business transport must use only the Linkerd inbound port: %+v", rule)
	}
	peer, err := metav1.LabelSelectorAsSelector(rule.From[0].PodSelector)
	if err != nil || !peer.Matches(labels.Set{"linkerd.io/control-plane-ns": MeshControlPlaneNamespace}) ||
		peer.Matches(labels.Set{}) || peer.Matches(labels.Set{"linkerd.io/control-plane-ns": "other"}) {
		t.Fatalf("unexpected Linkerd peer selector: %v (%v)", peer, err)
	}
}
