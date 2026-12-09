package networkpolicy

import (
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

func meshedApp(app string) map[string]string {
	return map[string]string{"app": app, "linkerd.io/control-plane-ns": "os-mesh"}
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
		From:  []netv1.NetworkPolicyPeer{namespacedPeer("user-system-"+tenant, meshedApp("systemserver"))},
		Ports: ports,
	}
}

func authProxyIngress(namespace, space string) netv1.NetworkPolicy {
	gateway := namespacedPeer("os-gateway", map[string]string{
		"gateway.envoyproxy.io/owning-gateway-name":      "app-gateway",
		"gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway",
		"app.kubernetes.io/component":                    "proxy", "app.kubernetes.io/managed-by": "envoy-gateway",
		"linkerd.io/control-plane-ns": "os-mesh",
	})
	frontend := namespacedPeer(space, map[string]string{"linkerd.io/control-plane-ns": "os-mesh"})
	frontend.PodSelector.MatchExpressions = []meta.LabelSelectorRequirement{{
		Key: "app", Operator: meta.LabelSelectorOpIn, Values: []string{"authelia", "olares-app", "wizard"},
	}}
	p := tenantIngress("authelia-app-gateway", namespace, map[string]string{"app": "systemserver"}, netv1.NetworkPolicyIngressRule{
		From: []netv1.NetworkPolicyPeer{gateway, frontend}, Ports: []netv1.NetworkPolicyPort{TCP(9091)},
	})
	p.Labels["app.kubernetes.io/component"] = "linkerd-mesh"
	return p
}

func systemServerIngress(namespace, space string) netv1.NetworkPolicy {
	return tenantIngress("olares-systemserver-bootstrap-mesh-ingress", namespace, meshedApp("systemserver"), netv1.NetworkPolicyIngressRule{
		From: []netv1.NetworkPolicyPeer{
			namespacedPeer("os-framework", meshedApp("authelia-backend")),
			namespacedPeer(space, meshedApp("olares-app")),
		},
		Ports: []netv1.NetworkPolicyPort{TCP(4143)},
	})
}
