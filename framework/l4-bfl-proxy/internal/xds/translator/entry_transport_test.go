package translator

import (
	"github.com/beclab/l4-bfl-proxy/internal/ir"
	tls "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestEntryTransportVerifiesPeerOnBothPorts(t *testing.T) {
	const host = "app-gateway-l4-mtls.os-gateway.svc.cluster.local"
	for _, port := range []uint32{8443, 9444} {
		c := buildL7Cluster(&ir.ClusterIR{Host: host, Port: port, UseDNS: true, UpstreamMTLS: &ir.UpstreamMTLSIR{SNI: host, ClientCertSDS: "client", TrustedCACerts: "issuer"}})
		require.Equal(t, "envoy.transport_sockets.tls", c.GetTransportSocket().GetName())
		var up tls.UpstreamTlsContext
		require.NoError(t, c.TransportSocket.GetTypedConfig().UnmarshalTo(&up))
		require.Equal(t, host, up.Sni)
		common := up.CommonTlsContext
		require.Equal(t, []string{"http/1.1"}, common.AlpnProtocols)
		require.Len(t, common.TlsCertificateSdsSecretConfigs, 1)
		require.Equal(t, "client", common.TlsCertificateSdsSecretConfigs[0].Name)
		check := common.GetCombinedValidationContext()
		require.Equal(t, "issuer", check.GetValidationContextSdsSecretConfig().GetName())
		names := check.GetDefaultValidationContext().GetMatchTypedSubjectAltNames()
		require.Len(t, names, 1)
		require.Equal(t, tls.SubjectAltNameMatcher_DNS, names[0].SanType)
		require.Equal(t, host, names[0].Matcher.GetExact())
	}
}
