package network

import (
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestTunnelInventory(t *testing.T) {
	node := func(name, ip string) core.Node {
		return core.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: map[string]string{"projectcalico.org/IPv4IPIPTunnelAddr": ip}}}
	}
	valid := []core.Node{node("a", "10.0.0.2"), node("b", "10.0.0.1"), node("c", "10.0.0.2")}
	got, err := Tunnels(&core.NodeList{Items: valid})
	require.NoError(t, err)
	require.Equal(t, []string{"10.0.0.1/32", "10.0.0.2/32"}, got)
	partial := &core.NodeList{ListMeta: metav1.ListMeta{Continue: "next"}, Items: valid}
	for _, bad := range []*core.NodeList{nil, partial, {Items: append(valid, node("bad", "0.0.0.0/0"))}} {
		got, err := Tunnels(bad)
		require.Error(t, err)
		require.Empty(t, got)
	}
}
