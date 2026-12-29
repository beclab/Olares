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

// Use only the enrolled node's connected private network, never an inferred
// public address or a Pod network. Local NodePort preserves the source address.
func wizardLAN(node string, nodes []core.Node, pin string) string {
	var lan string
	for _, n := range nodes {
		if n.Name != node || n.UID == "" || n.DeletionTimestamp != nil {
			continue
		}
		p, err := netip.ParsePrefix(n.Annotations["projectcalico.org/IPv4Address"])
		if err != nil || string(n.UID)+"@"+p.String() != pin || !p.Addr().Is4() || !p.Addr().IsGlobalUnicast() {
			return ""
		}
		if !slices.ContainsFunc(n.Status.Addresses, func(a core.NodeAddress) bool { return a.Type == core.NodeInternalIP && a.Address == p.Addr().String() }) {
			return ""
		}
		// Never infer a LAN from a public address, a host route or a broad prefix.
		lan = p.Masked().String()
		if !p.Addr().IsPrivate() || p.Bits() < 16 || p.Bits() > 30 {
			lan = netip.PrefixFrom(p.Addr(), 32).String()
		}
	}
	if lan == "" {
		return ""
	}
	p, _ := netip.ParsePrefix(lan)
	for _, n := range nodes {
		for _, raw := range append(slices.Clone(n.Spec.PodCIDRs), n.Spec.PodCIDR) {
			if raw == "" {
				continue
			}
			q, err := netip.ParsePrefix(raw)
			if err != nil || q.Overlaps(p) {
				return ""
			}
		}
		if ip, err := netip.ParseAddr(n.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"]); err == nil && p.Contains(ip) {
			return ""
		}
	}
	return lan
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
		cidr := wizardLAN(in.Wizard.Node, in.Nodes.Items, in.Wizard.Pin)
		if cidr == "" {
			return nil, fmt.Errorf("unverified wizard network")
		}
		p := policy(ns, wizardPolicy, meshed(selector{"app": "wizard"}))
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{{IPBlock: &net.IPBlock{CIDR: cidr}}}, Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 80)}}}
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
