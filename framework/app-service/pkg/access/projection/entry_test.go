package projection

import (
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	net "k8s.io/api/networking/v1"
)

func TestEntryHostsAreBoundedAndExpire(t *testing.T) {
	hosts := []string{"fd00::7", "10.0.0.1", "10.0.0.1"}
	p, err := access.EntryIngress(hosts)
	require.NoError(t, err)
	require.Equal(t, "os-gateway", p.Namespace)
	require.Equal(t, "app-gateway", p.Spec.PodSelector.MatchLabels["gateway.envoyproxy.io/owning-gateway-name"])
	require.Len(t, p.Spec.Ingress, 1)
	r := p.Spec.Ingress[0]
	require.Len(t, r.From, 2)
	require.Equal(t, "10.0.0.1/32", r.From[0].IPBlock.CIDR)
	require.Equal(t, "fd00::7/128", r.From[1].IPBlock.CIDR)
	require.Len(t, r.Ports, 2)
	for j, port := range []int32{8443, 9444} {
		require.Equal(t, port, r.Ports[j].Port.IntVal)
		require.Equal(t, "TCP", string(*r.Ports[j].Protocol))
	}
	none, err := access.EntryIngress(nil)
	require.NoError(t, err)
	require.Empty(t, none.Spec.Ingress)
	for _, bad := range []string{"", "10.0.0.0/8", "127.0.0.1", "::", "::ffff:10.0.0.1", "fe80::1%lo0"} {
		_, err = access.EntryIngress([]string{"10.0.0.1", bad})
		require.Error(t, err)
	}
	now := time.Now()
	base, err := Baseline(p.Namespace)
	require.NoError(t, err)
	i := Installation{EntryHosts: hosts, EvidenceUntil: now.Add(time.Minute), Network: []Handoff{{Name: p.Namespace, UID: "gw", Release: "v", Exclusive: true, Digest: Digest([]net.NetworkPolicy{p, base, meshIngress(p.Namespace)})}}}
	out, err := i.desired(t.Context(), access.Registry{}, now)
	require.NoError(t, err)
	require.ElementsMatch(t, []net.NetworkPolicy{meshIngress(p.Namespace), base, p}, out.Network)
	out, err = i.desired(t.Context(), access.Registry{}, i.EvidenceUntil)
	require.NoError(t, err)
	require.Equal(t, []net.NetworkPolicy{meshIngress(p.Namespace), base}, out.Network)
	i.EntryHosts = []string{"10.0.0.2"}
	_, err = i.desired(t.Context(), access.Registry{}, now)
	require.Error(t, err)
	i.Network[0].Name = "other"
	_, err = i.desired(t.Context(), access.Registry{}, now)
	require.Error(t, err)
}
