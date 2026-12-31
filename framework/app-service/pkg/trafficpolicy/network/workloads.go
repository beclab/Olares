package network

import (
	"fmt"
	"maps"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// WorkloadScope contains only selectors resolved from registered Services
// and dependency names from the installed Application.
type WorkloadScope struct {
	SharedChart bool
	References  []string
	Entrances   []map[string]string
}

func workloadPolicies(in Inputs) ([]net.NetworkPolicy, error) {
	ns, owner := in.Target.Namespace, in.Target.Owner
	if owner == "" || in.Nodes == nil || in.Nodes.Continue != "" || in.Nodes.RemainingItemCount != nil && *in.Nodes.RemainingItemCount != 0 ||
		platform(ns.Name) || strings.HasPrefix(ns.Name, "user-space-") || len(in.Internal)+len(in.Dependencies) != 0 {
		return nil, fmt.Errorf("invalid workload scope")
	}
	shared := ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue
	system := ns.Name == "user-system-"+owner
	rules := security.NetworkPolicies{security.NPAppSpace.DeepCopy()}
	rules.SetName("app-np")
	switch {
	case system:
		rules = security.NetworkPolicies{security.NPUserSystem.DeepCopy()}
		rules.SetName("user-system-np")
	case ns.Labels[constants.ApplicationNameLabel] == "" || ns.Labels[constants.ApplicationInstallUserLabel] != owner:
		return nil, fmt.Errorf("missing application registration")
	case ns.Labels[security.NamespaceMiddlewareLabel] == "true" && !shared && !in.Workload.SharedChart:
		rules = security.NetworkPolicies{security.NPAppSpace.DeepCopy()}
		// Middleware clients are installed application workloads and shared services.
		rules.Main().Spec.Ingress[0].From = append(rules.Main().Spec.Ingress[0].From, net.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{MatchLabels: selector{ownerLabel: owner}, MatchExpressions: []meta.LabelSelectorRequirement{
			{Key: ScopeLabel, Operator: meta.LabelSelectorOpExists}, {Key: constants.ApplicationNameLabel, Operator: meta.LabelSelectorOpExists},
		}}})
		rules.SetName("middleware-np")
	case in.Workload.SharedChart:
		rules = security.NetworkPolicies{security.NPSharedSpace.DeepCopy(), security.NPSystemProvider.DeepCopy(), security.NPSharedEntrance.DeepCopy()}
		rules.SetName("shared-np")
		security.ExcludeSharedEntrancePods(&rules.Main().Spec.PodSelector)
	case shared:
		rules = security.SharedNamespacePolicies()
		rules.SetName("app-np")
	}
	first := &rules.Main().Spec.Ingress[0]
	for _, peer := range first.From {
		if sel := peer.NamespaceSelector; sel != nil {
			if shared && sel.MatchLabels[typeLabel] == security.UserSpace {
				delete(sel.MatchLabels, ownerLabel)
			} else if _, ok := sel.MatchLabels[ownerLabel]; ok {
				sel.MatchLabels[ownerLabel] = owner
			}
		}
	}
	first.From = append(first.From, net.NetworkPolicyPeer{PodSelector: &meta.LabelSelector{}})
	for _, ref := range in.Workload.References {
		key := constants.ApplicationClusterDep
		if strings.HasSuffix(ref, ".*") {
			key = constants.ApplicationGroupClusterDep
			ref = strings.TrimSuffix(ref, ".*")
		}
		if ref != "" {
			first.From = append(first.From, net.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{MatchLabels: selector{key: ref}}})
		}
	}
	tunnels, _ := nodePeers(in.Nodes)
	var out []net.NetworkPolicy
	for _, rule := range rules {
		if rule == rules.Main() || rule.Name == security.SharedEntranceNetworkPolicyName {
			security.AppendNodeTunnelIngressRule(rule, tunnels)
		}
		p := policy(ns, rule.Name, nil)
		p.Spec = rule.Spec
		p.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
		if !system {
			unmeshed(&p)
		}
		out = append(out, p)
	}

	if !system {
		target := selector{}
		if shared || in.Workload.SharedChart {
			target[constants.AppSharedEntrancesLabel] = "true"
			out = append(out, sharedBackendTransport(in.Target))
		} else if len(in.Workload.Entrances) == 0 {
			if ns.Annotations["access.olares.io/network-installation"] != "" {
				p := policy(ns, "mesh-inbound", maps.Clone(proxy))
				addMeshAPI(&p.Spec)
				out = append(out, p)
			}
			return out, nil
		} else {
			// Multiple ports on the same backend must not expose unrelated Pods.
			first := in.Workload.Entrances[0]
			target = first
			for _, sel := range in.Workload.Entrances[1:] {
				if !maps.Equal(first, sel) {
					target = selector{}
					break
				}
			}
		}
		p := policy(ns, "mesh-inbound", target)
		p.Spec = GatewayTransport(target)
		out = append(out, p)
	}
	return out, nil
}

func sharedAppProxies(b Binding) selector {
	return meshed(selector{
		"io.bytetrade.app":              "true",
		constants.ApplicationNameLabel:  b.Namespace.Labels[constants.ApplicationNameLabel],
		constants.ApplicationOwnerLabel: b.Owner,
	})
}

// An entrance can call a sibling backend through Linkerd. Only explicitly
// classified backends may receive this traffic, leaving gateway isolation intact.
func sharedBackendTransport(b Binding) net.NetworkPolicy {
	from := sharedAppProxies(b)
	to := maps.Clone(from)
	to[constants.AppSharedEntrancesLabel] = "false"
	p := policy(b.Namespace, "same-namespace", to)
	p.Spec.Ingress = []net.NetworkPolicyIngressRule{{
		From:  []net.NetworkPolicyPeer{{PodSelector: &meta.LabelSelector{MatchLabels: from}}},
		Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 4143)},
	}}
	return p
}

// GatewayTransport is also the exact contract checked before publishing an entry.
func GatewayTransport(target map[string]string) net.NetworkPolicySpec {
	from := namespace("os-gateway")
	from.PodSelector = &meta.LabelSelector{MatchLabels: meshed(gateway)}
	spec := net.NetworkPolicySpec{PodSelector: meta.LabelSelector{MatchLabels: meshed(target)}, PolicyTypes: []net.PolicyType{net.PolicyTypeIngress}, Ingress: []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{from}, Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 4143)}}}}
	addMeshAPI(&spec)
	return spec
}

// One rule for all capabilities. The named port is an alias for Linkerd's
// existing inbound proxy on default-deny receivers only. Never give arbitrary
// applications numeric access to a legacy all-authenticated proxy.
func addMeshAPI(spec *net.NetworkPolicySpec) {
	spec.Ingress = append(spec.Ingress, net.NetworkPolicyIngressRule{
		Ports: namedPorts("mesh-api-in"),
		From: []net.NetworkPolicyPeer{{
			NamespaceSelector: &meta.LabelSelector{MatchExpressions: []meta.LabelSelectorRequirement{{Key: ScopeLabel, Operator: meta.LabelSelectorOpExists}}},
			PodSelector:       &meta.LabelSelector{MatchLabels: maps.Clone(proxy)},
		}},
	})
}
