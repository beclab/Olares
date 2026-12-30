package network

import (
	"fmt"
	"net/netip"
	"slices"

	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const wizardPolicy = "wizard-entry"

// The node pin identifies the installer, not the clients of its NodePort.
func wizardSources(in Inputs) ([]net.NetworkPolicyPeer, error) {
	if in.Nodes == nil || in.Wizard == nil || in.Nodes.Continue != "" || in.Nodes.RemainingItemCount != nil && *in.Nodes.RemainingItemCount != 0 {
		return nil, fmt.Errorf("incomplete wizard inventory")
	}
	block, err := nodePortBlock(in.Nodes.Items)
	if err != nil {
		return nil, err
	}
	for _, n := range in.Nodes.Items {
		if n.Name != in.Wizard.Node || n.UID == "" || n.DeletionTimestamp != nil {
			continue
		}
		p, err := netip.ParsePrefix(n.Annotations["projectcalico.org/IPv4Address"])
		if err != nil || string(n.UID)+"@"+p.String() != in.Wizard.Pin || !p.Addr().Is4() || !p.Addr().IsGlobalUnicast() ||
			!slices.ContainsFunc(n.Status.Addresses, func(a core.NodeAddress) bool { return a.Type == core.NodeInternalIP && a.Address == p.Addr().String() }) {
			break
		}
		for _, raw := range block.Except {
			if netip.MustParsePrefix(raw).Contains(p.Addr()) {
				return nil, fmt.Errorf("wizard node overlaps Pod network")
			}
		}
		// Calico may source cross-node forwarding from a node's tunnel address.
		tunnels, _ := nodePeers(in.Nodes)
		return append([]net.NetworkPolicyPeer{{IPBlock: block}}, tunnels...), nil
	}
	return nil, fmt.Errorf("unverified wizard node")
}

// Bootstrap is issued only for the currently enrolling Wizard.
type Bootstrap struct{ Node, Pin string }

func nodeRules(in Inputs) ([]net.NetworkPolicy, error) {
	ns := in.Target.Namespace
	if in.Nodes == nil || in.Nodes.Continue != "" || in.Nodes.RemainingItemCount != nil && *in.Nodes.RemainingItemCount != 0 {
		return nil, fmt.Errorf("incomplete node inventory")
	}
	if in.Wizard != nil {
		if role(in.Target) != "user-space" || len(in.WebhookHosts)+len(in.ProbeHosts) > 0 {
			return nil, fmt.Errorf("invalid wizard target")
		}
		sources, err := wizardSources(in)
		if err != nil {
			return nil, err
		}
		p := policy(ns, wizardPolicy, meshed(selector{"app": "wizard"}))
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: sources, Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 80)}}}
		return []net.NetworkPolicy{p}, nil
	}
	trusted := map[string]bool{}
	for _, node := range in.Nodes.Items {
		if node.DeletionTimestamp != nil || node.UID == "" {
			continue
		}
		for _, addr := range node.Status.Addresses {
			if addr.Type == core.NodeInternalIP {
				trusted[addr.Address] = true
			}
		}
		if tunnel := node.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"]; tunnel != "" {
			trusted[tunnel] = true
		}
	}
	p := policy(ns, "app-admission-nodes", selector{"tier": "app-admission"})
	webhook := []net.NetworkPolicyPort{port(core.ProtocolTCP, 8433)}
	switch ns.Name {
	case "os-mesh":
		if len(in.ProbeHosts) > 0 {
			return nil, fmt.Errorf("unexpected mesh probe")
		}
		p = policy(ns, "mesh-webhooks", selector{meshLabel: "os-mesh"})
		p.Spec.PodSelector.MatchExpressions = []meta.LabelSelectorRequirement{{Key: "linkerd.io/control-plane-component", Operator: meta.LabelSelectorOpIn, Values: []string{"proxy-injector", "destination"}}}
		webhook = namedPorts("proxy-injector", "sp-validator", "policy-https")
	case "os-framework":
	default:
		return nil, fmt.Errorf("misplaced webhook")
	}
	for _, listener := range []struct {
		hosts []netip.Addr
		ports []net.NetworkPolicyPort
	}{{in.WebhookHosts, webhook}, {in.ProbeHosts, []net.NetworkPolicyPort{port(core.ProtocolTCP, 6081)}}} {
		if len(listener.hosts) == 0 {
			continue
		}
		hosts := slices.Clone(listener.hosts)
		slices.SortFunc(hosts, netip.Addr.Compare)
		rule := net.NetworkPolicyIngressRule{Ports: listener.ports}
		for _, ip := range slices.Compact(hosts) {
			if !ip.IsGlobalUnicast() || ip.Is4In6() || ip.Zone() != "" || !trusted[ip.String()] {
				return nil, fmt.Errorf("invalid or untrusted admission host")
			}
			rule.From = append(rule.From, net.NetworkPolicyPeer{IPBlock: &net.IPBlock{CIDR: netip.PrefixFrom(ip, ip.BitLen()).String()}})
		}
		p.Spec.Ingress = append(p.Spec.Ingress, rule)
	}
	return []net.NetworkPolicy{p}, nil
}
