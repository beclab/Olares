package e2e

import (
	"testing"

	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"github.com/stretchr/testify/require"

	"github.com/beclab/l4-bfl-proxy/internal/message"
	"github.com/beclab/l4-bfl-proxy/internal/translator"
	xdstranslator "github.com/beclab/l4-bfl-proxy/internal/xds/translator"
)

// Check the final Envoy upstreams. An ordinary HTTP route uses the entry
// channel while the registry must remain reachable during image pulls.
func TestRegistryCoexistsWithGatewayMTLS(t *testing.T) {
	const zone = "alice.example.com"
	for _, tc := range []struct {
		name, cidr      string
		available, want bool
	}{
		{"available", "192.168.1.10/24", true, true},
		{"missing service", "192.168.1.10/24", false, false},
		{"invalid LAN", "0.0.0.0/0", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &message.UserInfo{Name: "alice", Namespace: "user-space-alice", Zone: zone, MasterNodeCIDR: tc.cidr, ServerNameDomains: []string{zone}, SSL: &message.SSLConfig{Zone: zone, CertData: "test", KeyData: "test"}}
			res := &message.Resources{Users: []*message.UserInfo{user}, RegistryAvailable: tc.available, RegistryPodCIDRs: []string{"10.233.64.0/18"}, EntryMTLS: &message.EntryMTLSMaterial{ClientCert: "test", ClientKey: "test", CA: "test"}}
			tr := translator.New(nil, nil, &translator.Config{SSLServerPort: 443, SSLProxyServerPort: 444, AppGatewayMTLS: true})
			model := tr.Translate(res)
			snapshot := xdstranslator.New(nil, nil).Translate(model)
			var upstreams = map[string]uint32{}
			gateway := map[uint32]bool{}
			for _, raw := range snapshot.Clusters {
				c := raw.(*cluster.Cluster)
				hosts := c.GetLoadAssignment().GetEndpoints()
				if len(hosts) == 0 {
					continue
				}
				socket := hosts[0].GetLbEndpoints()[0].GetEndpoint().GetAddress().GetSocketAddress()
				switch socket.GetAddress() {
				case translator.DefaultAppGatewayHost:
					require.Equal(t, "envoy.transport_sockets.tls", c.GetTransportSocket().GetName())
					gateway[socket.GetPortValue()] = true
				case "zot.os-platform.svc.cluster.local":
					require.Nil(t, c.GetTransportSocket())
					upstreams[c.GetName()] = socket.GetPortValue()
				}
			}
			require.True(t, gateway[translator.DefaultAppGatewayPort])
			require.True(t, gateway[translator.DefaultAppGatewayAuthPort])
			routes := map[string]string{}
			for _, raw := range snapshot.Routes {
				for _, vh := range raw.(*route.RouteConfiguration).GetVirtualHosts() {
					for _, host := range vh.GetDomains() {
						if host != "registry."+zone {
							continue
						}
						for _, r := range vh.GetRoutes() {
							m := r.GetMatch()
							routes[m.GetPrefix()+m.GetPath()] = r.GetRoute().GetCluster()
						}
					}
				}
			}
			if !tc.want {
				require.Empty(t, upstreams)
				require.Empty(t, routes)
				return
			}
			require.Equal(t, map[string]uint32{"system_registry": 5000, "system_registry_token": 8080}, upstreams)
			require.Equal(t, "system_registry", routes["/v2/"])
			for _, path := range []string{"/token", "/api/registry/tokens", "/api/registry/tokens/", "/api/registry/admin/"} {
				require.Equal(t, "system_registry_token", routes[path], path)
			}
		})
	}
}
