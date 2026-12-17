package projection

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const meshLabel = "linkerd.io/control-plane-ns"

func objectName(prefix string, key any) string {
	// Keys are internal structs containing strings, labels and port numbers.
	raw, err := json.Marshal(key)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("%s-%x", prefix, digest[:12])
}

func transportPorts(port int32) []net.NetworkPolicyPort {
	return []net.NetworkPolicyPort{{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(intstr.FromInt32(port))}}
}

// Mesh labels select candidates only. The destination proxy verifies the
// caller certificate, trust domain and HTTP grant. No per-tenant NP rules.
func meshIngress(ns string) net.NetworkPolicy {
	np := networkPolicy(ns, "mesh-inbound")
	selector := metav1.LabelSelector{MatchLabels: map[string]string{meshLabel: "os-mesh"}}
	peer := net.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{}, PodSelector: selector.DeepCopy()}
	np.Spec = net.NetworkPolicySpec{PodSelector: selector, PolicyTypes: []net.PolicyType{net.PolicyTypeIngress}, Ingress: []net.NetworkPolicyIngressRule{{Ports: transportPorts(4143), From: []net.NetworkPolicyPeer{peer}}}}
	return np
}
