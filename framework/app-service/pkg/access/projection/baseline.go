// Package projection computes desired objects without performing API writes.
package projection

import (
	"fmt"

	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

func networkPolicy(namespace, name string) net.NetworkPolicy {
	return net.NetworkPolicy{TypeMeta: metav1.TypeMeta{APIVersion: net.SchemeGroupVersion.String(), Kind: "NetworkPolicy"}, ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}}
}

// Baseline preserves local connectivity only for non-mesh receivers. An empty pod
// selector without a namespace selector never includes a remote pod.
func Baseline(namespace string) (net.NetworkPolicy, error) {
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		return net.NetworkPolicy{}, fmt.Errorf("invalid managed namespace")
	}
	p := networkPolicy(namespace, "allow-same-namespace")
	local := func() []net.NetworkPolicyPeer { return []net.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}} }
	p.Spec = net.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: meshLabel, Operator: metav1.LabelSelectorOpNotIn, Values: []string{"os-mesh"}}}},
		PolicyTypes: []net.PolicyType{net.PolicyTypeIngress},
		Ingress:     []net.NetworkPolicyIngressRule{{From: local()}},
	}
	return p, nil
}
