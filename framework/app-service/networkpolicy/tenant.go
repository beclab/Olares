package networkpolicy

import (
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Namespace names come from the validated tenant namespace or the enrolled
// ServiceAccount. Always bind the Pod and namespace selectors in the same peer.
func namespacedPeer(namespace string, labels map[string]string) netv1.NetworkPolicyPeer {
	return netv1.NetworkPolicyPeer{
		NamespaceSelector: &meta.LabelSelector{MatchLabels: map[string]string{core.LabelMetadataName: namespace}},
		PodSelector:       &meta.LabelSelector{MatchLabels: labels},
	}
}

func meshedSelector(selector map[string]string) map[string]string {
	selector["linkerd.io/control-plane-ns"] = "os-mesh"
	return selector
}

func tenantIngress(name, namespace string, target map[string]string, rules ...netv1.NetworkPolicyIngressRule) netv1.NetworkPolicy {
	return netv1.NetworkPolicy{
		TypeMeta:   meta.TypeMeta{APIVersion: netv1.SchemeGroupVersion.String(), Kind: "NetworkPolicy"},
		ObjectMeta: meta.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{OwnerLabel: Owner}},
		Spec: netv1.NetworkPolicySpec{
			PodSelector: meta.LabelSelector{MatchLabels: target},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress:     rules,
		},
	}
}

func systemServerRule(tenant string, ports ...netv1.NetworkPolicyPort) netv1.NetworkPolicyIngressRule {
	return netv1.NetworkPolicyIngressRule{
		From:  []netv1.NetworkPolicyPeer{namespacedPeer("user-system-"+tenant, meshedSelector(rules.WorkloadSelector("tenant-system.systemserver")))},
		Ports: ports,
	}
}

// Bind the reviewed source scope to the namespace of this tenant incarnation.
func tenantTemplate(key, namespace, space string) netv1.NetworkPolicy {
	p := template(key)
	p.Namespace = namespace
	for _, r := range p.Spec.Ingress {
		for _, peer := range r.From {
			if ns := peer.NamespaceSelector; ns != nil && ns.MatchLabels[core.LabelMetadataName] == "tenant-space" {
				ns.MatchLabels[core.LabelMetadataName] = space
			}
		}
	}
	return *p
}
