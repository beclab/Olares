package translator

import (
	"testing"

	"github.com/beclab/l4-bfl-proxy/internal/ir"
	"github.com/beclab/l4-bfl-proxy/internal/message"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTranslateKeepsSharedEntrySDSWithServingObligationsOnly(t *testing.T) {
	tr := &Translator{cfg: &Config{SSLServerPort: 443, SSLProxyServerPort: 444, AppGatewayMTLS: true}}
	material := &message.EntryMTLSMaterial{ClientCert: "client-cert", ClientKey: "client-key", CA: "ca"}
	ssl := &message.SSLConfig{Zone: "alice.example.test", CertData: "cert", KeyData: "key"}
	for _, tc := range []struct {
		name             string
		users            []*message.UserInfo
		unavailableUsers []string
		wantSDS          bool
	}{
		{name: "first-user bootstrap"},
		{name: "invite only", users: []*message.UserInfo{{Name: "invite", IsEphemeral: true, SSL: ssl}}},
		{name: "lost user certificate", unavailableUsers: []string{"alice"}, wantSDS: true},
		{name: "regular user with TLS", users: []*message.UserInfo{{Name: "alice", Namespace: "user-space-alice",
			SSL: ssl, ServerNameDomains: []string{ssl.Zone}}}, wantSDS: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xds := tr.Translate(&message.Resources{Users: tc.users, EntryMTLS: material, UnavailableEntryUsers: tc.unavailableUsers})
			entries := 0
			for _, secret := range xds.Secrets {
				if secret.Name == appGatewayClientCertSDS || secret.Name == appGatewayTrustedCASDS {
					entries++
				}
			}
			if tc.wantSDS && entries != 2 || !tc.wantSDS && entries != 0 {
				t.Fatalf("unexpected shared Entry SDS count %d", entries)
			}
			if !tc.wantSDS && (len(xds.HTTPListeners) != 0 || len(xds.Listeners) != 1 || xds.Listeners[0].Port != 81) {
				t.Fatal("bootstrap must retain its HTTP redirect and avoid partial HTTPS listeners")
			}
		})
	}
}


func TestEntryMTLSRejectsRawTCPExposureOfHTTPEndpoint(t *testing.T) {
	tr := &Translator{cfg: &Config{AppGatewayMTLS: true}}
	resources := &message.Resources{Users: []*message.UserInfo{
		{Name: "alice", Apps: []*message.AppInfo{{Namespace: "shared",
			Entrances: []*message.EntranceInfo{{Host: "frontend", Port: 8080}},
		}}},
		{Name: "bob", Apps: []*message.AppInfo{{Namespace: "shared",
			Ports: []*message.PortInfo{
				{Host: "frontend", Port: 8080, ExposePort: 30080},
				{Host: "frontend", Port: 8080, ExposePort: 30081, Protocol: " TCP "},
				{Host: "frontend", Port: 8080, ExposePort: 30082, Protocol: "udp"},
				{Host: "frontend", Port: 3389, ExposePort: 33389, Protocol: "tcp"},
			},
		}}},
	}}
	clusters := make(map[string]*ir.ClusterIR)
	listeners := tr.buildStreamListeners(resources, clusters)
	require.Len(t, listeners, 2)
	assert.NotContains(t, clusters, "stream_tcp_bob_30080")
	assert.NotContains(t, clusters, "stream_tcp_bob_30081")
	assert.Contains(t, clusters, "stream_udp_bob_30082")
	assert.Contains(t, clusters, "stream_tcp_bob_33389")
}
