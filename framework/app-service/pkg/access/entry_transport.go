package access

import (
	"fmt"
	"net/netip"
	"slices"

	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

// EntryIngress accepts only observed addresses of enrolled host-network L4
// instances. An IP limits reachability; the listener must verify the client
// certificate independently. The Service and target port numbers coincide.
func EntryIngress(hosts []string) (net.NetworkPolicy, error) {
	p := net.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "entry-l4", Namespace: "os-gateway"}, Spec: net.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
			"gateway.envoyproxy.io/owning-gateway-name":      "app-gateway",
			"gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway",
			"app.kubernetes.io/component":                    "proxy",
			"app.kubernetes.io/managed-by":                   "envoy-gateway",
			"app.kubernetes.io/name":                         "envoy",
		}},
		PolicyTypes: []net.PolicyType{net.PolicyTypeIngress},
	}}
	peers, err := EntryPeers(hosts)
	if err != nil {
		return net.NetworkPolicy{}, err
	}
	if len(peers) > 0 {
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: peers, Ports: append(entryPorts(8443), entryPorts(9444)...)}}
	}
	return p, nil
}

// EntryPeers never expands an enrolled host into a network range.
func EntryPeers(hosts []string) ([]net.NetworkPolicyPeer, error) {
	var peers []net.NetworkPolicyPeer
	for _, host := range slices.Compact(slices.Sorted(slices.Values(hosts))) {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.Is4In6() || ip.String() != host {
			return nil, fmt.Errorf("invalid Entry source address")
		}
		peers = append(peers, net.NetworkPolicyPeer{IPBlock: &net.IPBlock{CIDR: netip.PrefixFrom(ip, ip.BitLen()).String()}})
	}
	return peers, nil
}

func entryPorts(port int32) []net.NetworkPolicyPort {
	return []net.NetworkPolicyPort{{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(intstr.FromInt32(port))}}
}
