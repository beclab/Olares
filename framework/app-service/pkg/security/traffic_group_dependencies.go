package security

import (
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	KubernetesAPINamespace  = "default"
	KubernetesAPIName       = "kubernetes"
	CoreDNSServiceName      = "coredns"
	coreDNSIngressName      = "olares-traffic-group-coredns-ingress"
	kubernetesAPIEgressName = "olares-traffic-group-kube-api-egress"
)

var platformAPIClients = rules.Derived(func() []rules.ControlPeer { return rules.APIClients() })

func KubernetesAPIPolicyNamespaces() []string {
	namespaces := []string{metav1.NamespaceSystem, "os-framework"}
	for _, client := range platformAPIClients() {
		if !slices.Contains(namespaces, client.Namespace) {
			namespaces = append(namespaces, client.Namespace)
		}
	}
	return namespaces
}

func UsesKubernetesAPIPolicy(namespace string) bool {
	return IsUserSystemNamespaces(namespace) || IsUserSpaceNamespaces(namespace) ||
		slices.Contains(KubernetesAPIPolicyNamespaces(), namespace)
}

func BuildTrafficGroupDependencyPolicies(namespace string, service *corev1.Service, endpoints *corev1.Endpoints) []netv1.NetworkPolicy {
	var selector map[string]string
	var policies []netv1.NetworkPolicy
	switch namespace {
	case metav1.NamespaceSystem:
		selector = map[string]string{"k8s-app": "kube-dns"}
		policies = append(policies, coreDNSIngress(namespace))
	case "os-framework":
		selector = platformAuthelia.selector
	}
	rules := catalog.KubernetesAPIEgress(service, endpoints)
	if IsUserSystemNamespaces(namespace) {
		policies = append(policies, apiEgressPolicy(namespace, kubernetesAPIEgressName+"-systemserver",
			map[string]string{"app": "systemserver"}, rules))
	}
	if IsUserSpaceNamespaces(namespace) {
		policies = append(policies, apiEgressPolicy(namespace, kubernetesAPIEgressName+"-bfl",
			map[string]string{"tier": "bfl"}, rules))
	}
	if selector != nil {
		policies = append(policies, apiEgressPolicy(namespace, kubernetesAPIEgressName, selector, rules))
	}
	for _, client := range platformAPIClients() {
		if client.Namespace == namespace {
			policies = append(policies, apiEgressPolicy(namespace, kubernetesAPIEgressName+"-"+client.Name, client.Selector, rules))
		}
	}
	if namespace == "os-framework" {
		policies = append(policies, apiEgressPolicy(namespace, "olares-platform-app-service-catalog-probe-egress",
			map[string]string{"tier": "app-service"}, []netv1.NetworkPolicyEgressRule{{
				To:    []netv1.NetworkPolicyPeer{platformPeer(namespace, map[string]string{"tier": "app-admission"})},
				Ports: []netv1.NetworkPolicyPort{tcpPort(8433)},
			}}))
	}
	return append(policies, platformWebhookPolicies(namespace, service, rules)...)
}

func coreDNSIngress(namespace string) netv1.NetworkPolicy {
	return netv1.NetworkPolicy{
		ObjectMeta: npMeta(coreDNSIngressName, namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress: []netv1.NetworkPolicyIngressRule{{
				From:  []netv1.NetworkPolicyPeer{catalog.ClusterPodPeer()},
				Ports: []netv1.NetworkPolicyPort{tcpPort(53), udpPort(53)},
			}},
		},
	}
}

// ControlPlaneIngress limits webhook callers to the API server's addresses.
func ControlPlaneIngress(namespace string, service *corev1.Service, endpoints *corev1.Endpoints) []netv1.NetworkPolicy {
	policies := platformWebhookPolicies(namespace, service, catalog.KubernetesAPIEgress(service, endpoints))
	if namespace == metav1.NamespaceSystem {
		policies = append(policies, coreDNSIngress(namespace))
	}
	return policies
}

func CoreDNSEgressRule(service *corev1.Service) netv1.NetworkPolicyEgressRule {
	return catalog.CoreDNSEgressRule(service)
}

func apiEgressPolicy(namespace, name string, selector map[string]string, rules []netv1.NetworkPolicyEgressRule) netv1.NetworkPolicy {
	return netv1.NetworkPolicy{
		ObjectMeta: npMeta(name, namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: selector},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
			Egress:      rules,
		},
	}
}

var platformWebhooks = rules.Derived(func() []rules.ControlPeer { return rules.Webhooks() })

// A ClusterIP is a destination, not an API server source. Only the discovered
// control-plane endpoints are eligible to call these platform webhook ports.
func platformWebhookPolicies(namespace string, service *corev1.Service, apiRules []netv1.NetworkPolicyEgressRule) []netv1.NetworkPolicy {
	var peers []netv1.NetworkPolicyPeer
	if service != nil {
		serviceIPs := make(map[string]struct{})
		for _, ip := range serviceClusterIPs(service) {
			serviceIPs[exactIPCIDR(ip)] = struct{}{}
		}
		for _, rule := range apiRules {
			peer := rule.To[0]
			if _, virtual := serviceIPs[peer.IPBlock.CIDR]; !virtual && !slices.ContainsFunc(peers, func(existing netv1.NetworkPolicyPeer) bool {
				return existing.IPBlock.CIDR == peer.IPBlock.CIDR
			}) {
				peers = append(peers, peer)
			}
		}
	}
	var policies []netv1.NetworkPolicy
	for _, hook := range platformWebhooks() {
		if hook.Namespace != namespace {
			continue
		}
		policy := netv1.NetworkPolicy{
			ObjectMeta: npMeta("olares-platform-webhook-"+hook.Name, namespace),
			Spec: netv1.NetworkPolicySpec{
				PodSelector: metav1.LabelSelector{MatchLabels: hook.Selector},
				PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			},
		}
		if len(peers) > 0 {
			policy.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{From: peers, Ports: []netv1.NetworkPolicyPort{tcpPort(hook.Port)}}}
		}
		policies = append(policies, policy)
	}
	return policies
}
