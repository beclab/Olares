package network

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// SystemPeer identifies the platform namespaces registered by the installer.
// The peer role remains immutable across upgrades. It no longer exempts a
// namespace from the single-writer policy.
func SystemPeer(ns *core.Namespace) bool {
	return platform(ns.Name) && ns.Name != "os-protected" && ns.Annotations["access.olares.io/network-role"] == "peer"
}

func systemPolicies(ns *core.Namespace, nodes *core.NodeList) ([]net.NetworkPolicy, error) {
	if nodes == nil || nodes.Continue != "" || nodes.RemainingItemCount != nil && *nodes.RemainingItemCount != 0 {
		return nil, fmt.Errorf("incomplete platform node inventory")
	}
	var out []net.NetworkPolicy
	add := func(name string, spec net.NetworkPolicySpec) {
		p := policy(ns, name, nil)
		p.Spec = *spec.DeepCopy()
		p.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
		out = append(out, p)
	}
	local := net.NetworkPolicyPeer{PodSelector: &meta.LabelSelector{}}
	self := net.NetworkPolicySpec{Ingress: []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{local}}}}
	switch ns.Name {
	case "os-framework", "os-platform":
		base := security.NPOSSystem.DeepCopy()
		base.Spec.Ingress[0].From = []net.NetworkPolicyPeer{namespace("os-framework"), namespace("os-platform"), namespace("os-protected"), local}
		add("os-system-np", base.Spec)
		for _, extra := range []*net.NetworkPolicy{&security.NPSystemProvider, &security.NPSystemMiddleware, &security.NPOpenTelemetryCollector} {
			add(extra.Name, extra.Spec)
		}
	case "os-network":
		base := security.NPOSNetwork.DeepCopy()
		base.Spec.Ingress[0].From = []net.NetworkPolicyPeer{namespace("kube-system"), namespace("kubesphere-system"), local}
		add("os-network-np", base.Spec)
	case "os-gateway":
		add("gateway-internal", self)
		add("gateway-mesh", security.NewAppGatewayMeshNPOsGateway().Spec)
	case "os-mesh":
		add("mesh-internal", self)
		add("gateway-mesh", security.NewAppGatewayMeshNPOsMesh().Spec)
	default:
		return nil, fmt.Errorf("unknown platform namespace %s", ns.Name)
	}
	// Calico and host-network sources are not matched by Pod selectors.
	// Never emit an empty From (which would admit every address).
	tunnels, hosts := nodePeers(nodes)
	if len(tunnels) > 0 && (ns.Name == "os-network" || ns.Name == "os-platform" || ns.Name == "os-framework") {
		out[0].Spec.Ingress = append(out[0].Spec.Ingress, net.NetworkPolicyIngressRule{From: tunnels})
	}
	if len(hosts) > 0 {
		switch ns.Name {
		case "os-mesh":
			p := policy(ns, "mesh-webhooks", maps.Clone(proxy))
			p.Spec.PodSelector.MatchExpressions = []meta.LabelSelectorRequirement{{Key: "linkerd.io/control-plane-component", Operator: meta.LabelSelectorOpIn, Values: []string{"proxy-injector", "destination"}}}
			p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: hosts, Ports: namedPorts("proxy-injector", "sp-validator", "policy-https")}}
			out = append(out, p)
		case "os-gateway":
			p := policy(ns, "gateway-node-entry", maps.Clone(gateway))
			p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: hosts, Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 8443), port(core.ProtocolTCP, 9444)}}}
			out = append(out, p)
		}
	}
	for i := range out {
		// A legacy allow must never select an injected receiver. Control plane
		// traffic and the external TLS listeners are explicit exceptions.
		if ns.Name != "os-mesh" && out[i].Name != "gateway-node-entry" && out[i].Name != "gateway-mesh" {
			unmeshed(&out[i])
		}
	}
	if ns.Name == "os-framework" {
		// Search3 cannot authenticate callers. Only its meshed provider may
		// reach the legacy HTTP server, even from within os-framework.
		out[0].Spec.PodSelector.MatchExpressions = append(out[0].Spec.PodSelector.MatchExpressions,
			meta.LabelSelectorRequirement{Key: "app", Operator: meta.LabelSelectorOpNotIn, Values: []string{"search3"}})
		provider := meshed(selector{"app": "system-provider"})
		search := selector{"app": "search3"}
		for _, route := range []struct {
			name     string
			from, to selector
			port     int32
		}{
			{"search3-backend", provider, search, 8080},
			{"search3-sources", search, provider, 18081},
		} {
			p := policy(ns, route.name, route.to)
			p.Spec.Ingress = []net.NetworkPolicyIngressRule{{
				From:  []net.NetworkPolicyPeer{{PodSelector: &meta.LabelSelector{MatchLabels: route.from}}},
				Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, route.port)},
			}}
			out = append(out, p)
		}
	}
	if ns.Name == "os-framework" && len(hosts) > 0 {
		verify := policy(ns, "auth-token-verify-node", meshed(selector{"app": "authelia-backend"}))
		verify.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: hosts, Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 9091)}}}
		out = append(out, verify)
		p := policy(ns, "provider-node", meshed(selector{"app": "system-provider"}))
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: hosts, Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 28080)}}}
		out = append(out, p)
	}
	return out, nil
}

func nodePeers(nodes *core.NodeList) (tunnels, hosts []net.NetworkPolicyPeer) {
	addresses := map[string]bool{}
	add := func(raw string, tunnel bool) {
		ip, err := netip.ParseAddr(raw)
		if err == nil && ip.IsGlobalUnicast() && !ip.Is4In6() && (!tunnel || ip.Is4() && ip.IsPrivate()) {
			k := netip.PrefixFrom(ip, ip.BitLen()).String()
			addresses[k] = addresses[k] || tunnel
		}
	}
	for _, n := range nodes.Items {
		if n.UID == "" || n.DeletionTimestamp != nil {
			continue
		}
		add(n.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"], true)
		for _, a := range n.Status.Addresses {
			if a.Type == core.NodeInternalIP {
				add(a.Address, false)
			}
		}
	}
	for _, cidr := range slices.Sorted(maps.Keys(addresses)) {
		p := net.NetworkPolicyPeer{IPBlock: &net.IPBlock{CIDR: cidr}}
		hosts = append(hosts, p)
		if addresses[cidr] {
			tunnels = append(tunnels, p)
		}
	}
	return
}

func namespace(name string) net.NetworkPolicyPeer {
	return net.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{MatchLabels: selector{core.LabelMetadataName: name}}}
}

// Keep the release NodePort source range and exclude all assigned IPv4 Pod
// networks. Both the direct listeners and the Wizard use this same boundary.
func nodePortBlock(nodes []core.Node) (*net.IPBlock, error) {
	external := security.NPUserSpace.Spec.Ingress[1].From[0].IPBlock.DeepCopy()
	defaultPods := netip.MustParsePrefix(external.Except[0])
	for _, node := range nodes {
		for _, raw := range append(slices.Clone(node.Spec.PodCIDRs), node.Spec.PodCIDR) {
			if raw == "" {
				continue
			}
			cidr, err := netip.ParsePrefix(raw)
			if err != nil || cidr.Bits() == 0 || cidr.Addr().Is4In6() {
				return nil, fmt.Errorf("invalid node Pod CIDR")
			}
			if cidr.Addr().Is4() && (cidr.Bits() < defaultPods.Bits() || !defaultPods.Contains(cidr.Addr())) {
				external.Except = append(external.Except, cidr.Masked().String())
			}
		}
	}
	slices.Sort(external.Except)
	external.Except = slices.Compact(external.Except)
	return external, nil
}

// Partition direct listeners from proxy traffic. Keep isolation on every Pod.
func directPolicies(in Inputs) ([]net.NetworkPolicy, error) {
	ns := in.Target.Namespace
	var out []net.NetworkPolicy
	local := net.NetworkPolicyPeer{PodSelector: &meta.LabelSelector{}}
	add := func(name string, base *net.NetworkPolicy) {
		p := policy(ns, name, nil)
		p.Spec = base.DeepCopy().Spec
		p.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
		unmeshed(&p)
		// Never let the general NodePort rule expose a Wizard missing its proxy.
		if role(in.Target) == "user-space" {
			p.Spec.PodSelector.MatchExpressions = append(p.Spec.PodSelector.MatchExpressions, meta.LabelSelectorRequirement{
				Key: "app", Operator: meta.LabelSelectorOpNotIn, Values: []string{"wizard"},
			})
		}
		out = append(out, p)
	}
	switch role(in.Target) {
	case "os-protected":
		base := security.NPOSProtected.DeepCopy()
		event := namespace("os-framework")
		event.PodSelector = &meta.LabelSelector{MatchLabels: selector{"app": "tapr-sysevent"}}
		base.Spec.Ingress[0].From = []net.NetworkPolicyPeer{event, local}
		add("os-protected-np", base)
		add(security.NPSystemProvider.Name, &security.NPSystemProvider)
	case "user-space":
		base := security.NPUserSpace.DeepCopy()
		base.Spec.Ingress[0].From = []net.NetworkPolicyPeer{
			namespace("user-system-" + in.Target.Owner), namespace("os-framework"), namespace("os-platform"), namespace("os-network"),
		}
		base.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels[ownerLabel] = in.Target.Owner
		if in.Nodes != nil {
			external, err := nodePortBlock(in.Nodes.Items)
			if err != nil {
				return nil, err
			}
			base.Spec.Ingress[1].From[0].IPBlock = external
			tunnels, _ := nodePeers(in.Nodes)
			security.AppendNodeTunnelIngressRule(base, tunnels)
		}
		add("user-space-np", base)
		same := policy(ns, "same-namespace", nil)
		same.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{local}}}
		add("same-namespace", &same)
	}
	return out, nil
}
