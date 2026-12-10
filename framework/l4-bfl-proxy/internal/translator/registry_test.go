package translator

import (
	"testing"

	"github.com/beclab/l4-bfl-proxy/internal/ir"
	"github.com/beclab/l4-bfl-proxy/internal/message"
	"github.com/stretchr/testify/require"
)

func TestRegistryHTTPSOnlyRoutesOnLANListener(t *testing.T) {
	tr := &Translator{cfg: &Config{SSLServerPort: 443, SSLProxyServerPort: 444}}
	resources := &message.Resources{Users: []*message.UserInfo{{
		Name: "alice", DenyAll: true, MasterNodeCIDR: "192.168.1.10/24", ServerNameDomains: []string{"alice.example.com"},
		SSL: &message.SSLConfig{Zone: "alice.example.com", CertData: "cert", KeyData: "key"},
	}}}

	registryOnLAN := func(xds *ir.Xds) *ir.VirtualHostIR {
		t.Helper()
		var registry *ir.VirtualHostIR
		for _, listener := range xds.HTTPListeners {
			for _, host := range listener.VirtualHosts {
				if host.Name == "registry_alice" {
					require.Equal(t, uint32(443), listener.Port)
					require.False(t, listener.ProxyProtocol)
					registry = host
				}
			}
		}
		return registry
	}

	require.Nil(t, registryOnLAN(tr.Translate(resources)))
	resources.RegistryAvailable = true
	resources.RegistryPodCIDRs = []string{"10.233.64.0/18"}
	registry := registryOnLAN(tr.Translate(resources))
	require.NotNil(t, registry)
	require.Equal(t, []string{"registry.alice.example.com"}, registry.Domains)
	require.Equal(t, []string{"192.168.1.0/24", vpnCIDR, "10.233.64.0/18"}, registry.SourceCIDRs)
	require.Len(t, registry.Routes, 5)
	require.Equal(t, "/v2/", registry.Routes[0].PathPrefix)
	require.True(t, registry.Routes[0].DisableRequestTimeout)
	require.Equal(t, "https://registry.alice.example.com/token", registry.Routes[0].RegistryRealm)
	require.Nil(t, registry.Routes[0].ExtAuth)
	require.Equal(t, "/token", registry.Routes[1].PathExact)
	require.Nil(t, registry.Routes[1].ExtAuth)
	require.Equal(t, "/api/registry/tokens", registry.Routes[2].PathExact)
	require.Equal(t, "/api/registry/tokens/", registry.Routes[3].PathPrefix)
	require.Equal(t, "authelia_backend_alice", registry.Routes[2].ExtAuth.Cluster)
	require.Equal(t, "authelia_backend_alice", registry.Routes[3].ExtAuth.Cluster)
	require.Equal(t, "desktop.alice.example.com", registry.Routes[2].ExtAuth.PolicyHost)
	require.Equal(t, "desktop.alice.example.com", registry.Routes[3].ExtAuth.PolicyHost)
}

func TestRegistryUsesEachUsersRealm(t *testing.T) {
	tr := &Translator{cfg: &Config{SSLServerPort: 443, SSLProxyServerPort: 444}}
	resources := &message.Resources{RegistryAvailable: true, RegistryPodCIDRs: []string{"172.20.0.0/16"}}
	for _, username := range []string{"alice", "bob", "charlie"} {
		zone := username + ".example.com"
		user := &message.UserInfo{
			Name: username, MasterNodeCIDR: "192.168.1.10/24", ServerNameDomains: []string{zone, username + ".olares.local"},
			SSL: &message.SSLConfig{Zone: zone, CertData: "cert", KeyData: "key"},
		}
		if username == "charlie" {
			user.MasterNodeCIDR = ""
		}
		resources.Users = append(resources.Users, user)
	}

	realms := map[string]string{}
	redirects := map[string]string{}
	for _, listener := range tr.Translate(resources).HTTPListeners {
		for _, host := range listener.VirtualHosts {
			for _, route := range host.Routes {
				if route.RedirectScheme != "" {
					require.False(t, listener.ProxyProtocol)
					require.Equal(t, []string{"192.168.1.0/24", vpnCIDR, "172.20.0.0/16"}, host.SourceCIDRs)
					redirects[host.Domains[0]] = route.RedirectScheme
				}
				if route.RegistryRealm != "" {
					if listener.ProxyProtocol {
						require.Equal(t, uint32(444), listener.Port)
						require.Len(t, host.Routes, 2)
						require.Equal(t, "/token", host.Routes[1].PathExact)
						require.Equal(t, []string{"192.168.1.0/24", vpnCIDR, "172.20.0.0/16"}, host.SourceCIDRs)
					} else {
						require.Equal(t, uint32(443), listener.Port)
						require.Equal(t, []string{"192.168.1.0/24", vpnCIDR, "172.20.0.0/16"}, host.SourceCIDRs)
					}
					realms[host.Domains[0]] = route.RegistryRealm
				}
			}
		}
	}
	require.Equal(t, map[string]string{
		"registry.alice.example.com":  "https://registry.alice.example.com/token",
		"registry.bob.example.com":    "https://registry.bob.example.com/token",
		"registry.alice.olares.local": "http://registry.alice.olares.local/token",
		"registry.bob.olares.local":   "http://registry.bob.olares.local/token",
	}, realms)
	require.Equal(t, map[string]string{
		"registry.alice.olares.local": "http",
		"registry.bob.olares.local":   "http",
	}, redirects)
}

func TestRegistryAdministrationRoutesOnRegistryHTTPS(t *testing.T) {
	tr := &Translator{cfg: &Config{SSLServerPort: 443, SSLProxyServerPort: 444}}
	user := &message.UserInfo{
		Name: "alice", MasterNodeCIDR: "192.168.1.10/24",
		ServerNameDomains: []string{"alice.example.com", "alice.olares.local"},
		SSL:               &message.SSLConfig{Zone: "alice.example.com", CertData: "cert", KeyData: "key"},
		Apps: []*message.AppInfo{{
			Name: "olares-app", Appid: "olares-app", IsSysApp: true, Namespace: "user-space-alice",
			Entrances: []*message.EntranceInfo{{Name: "settings", Host: "settings", Port: 80}},
			Settings: map[string]string{
				"defaultThirdLevelDomainConfig": `[{"appName":"olares-app","entranceName":"settings","thirdLevelDomain":"settings"}]`,
			},
		}},
	}
	for _, available := range []bool{false, true} {
		resources := &message.Resources{Users: []*message.UserInfo{user}, RegistryAvailable: available}
		var adminRouteFound bool
		var settingsFound bool
		for _, listener := range tr.Translate(resources).HTTPListeners {
			for _, host := range listener.VirtualHosts {
				if listener.Port == 443 && host.Domains[0] == "settings.alice.example.com" {
					settingsFound = true
				}
				for _, route := range host.Routes {
					if route.PathPrefix != "/api/registry/admin/" {
						continue
					}
					require.Equal(t, uint32(443), listener.Port)
					require.False(t, listener.ProxyProtocol)
					require.Equal(t, []string{"registry.alice.example.com"}, host.Domains)
					require.Equal(t, registryTokenCluster, route.Cluster)
					require.NotNil(t, route.ExtAuth)
					require.Equal(t, "authelia_backend_alice", route.ExtAuth.Cluster)
					require.Equal(t, "desktop.alice.example.com", route.ExtAuth.PolicyHost)
					adminRouteFound = true
				}
			}
		}
		require.True(t, settingsFound)
		require.Equal(t, available, adminRouteFound)
	}
}
