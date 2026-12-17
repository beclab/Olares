package translator

import (
	extauthzv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_authz/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"strings"
	"testing"

	"github.com/beclab/l4-bfl-proxy/internal/ir"
)

func TestPackedEnvoyConfigUsesStableWireVersions(t *testing.T) {
	first, err := structpb.NewStruct(map[string]any{"z": "same", "a": "value", "second": map[string]any{"b": true, "a": false}})
	require.NoError(t, err)
	want, err := (proto.MarshalOptions{Deterministic: true}).Marshal(first)
	require.NoError(t, err)
	for range 64 {
		require.Equal(t, want, mustAny(first).Value)
	}
	first.Fields["a"] = structpb.NewStringValue("changed")
	require.NotEqual(t, want, mustAny(first).Value)
}
func TestEntryAuthorizationFilterDoesNotAssertTenant(t *testing.T) {
	const name = "authelia_backend_alice"
	filter := buildExtAuthzFilter(name, map[string]*ir.ClusterIR{
		name: {Name: name, Host: "gateway.internal", Port: 9444, UpstreamMTLS: &ir.UpstreamMTLSIR{}},
	}, "alice")
	require.NotNil(t, filter)
	var config extauthzv3.ExtAuthz
	require.NoError(t, filter.GetTypedConfig().UnmarshalTo(&config))
	require.False(t, config.GetFailureModeAllow())
	service := config.GetHttpService()
	require.Equal(t, "https://gateway.internal:9444", service.GetServerUri().GetUri())
	require.Equal(t, name, service.GetServerUri().GetCluster())
	require.Equal(t, "/api/verify/", service.GetPathPrefix())
	for _, header := range service.GetAuthorizationRequest().GetHeadersToAdd() {
		if strings.EqualFold(header.Key, "X-BFL-USER") {
			require.Empty(t, header.Value, "entry listener must resolve the tenant from the registered authority")
		}
		require.NotEqual(t, "X-Olares-Auth-Tenant", header.Key)
	}
}

func TestEntryRejectsDownstreamIdentityAndForwardingClaims(t *testing.T) {
	var remove, prefixes []string
	for _, m := range clientHeaderSanitizationMutations(true) {
		if m.GetRemove() != "" {
			remove = append(remove, m.GetRemove())
			continue
		}
		matcher := m.GetRemoveOnMatch().GetKeyMatcher()
		require.True(t, matcher.GetIgnoreCase())
		prefixes = append(prefixes, matcher.GetPrefix())
	}
	for _, name := range []string{"x-bfl-user", "x-caller-user", "x-olares-caller-jwt", "x-olares-auth-tenant", "forwarded", "x-forwarded-for", "x-real-ip", "x-original-url", "x-original-method"} {
		require.Contains(t, remove, name)
	}
	require.ElementsMatch(t, []string{"remote-", "authelia-"}, prefixes)
	auth := buildAutheliaHttpService("authelia_backend_alice", &ir.ClusterIR{Host: "entry", Port: 9444, UpstreamMTLS: &ir.UpstreamMTLSIR{}}, "/api/verify/", "alice", "desktop.alice.local")
	require.Equal(t, "https://entry:9444", auth.ServerUri.Uri)
	for _, h := range auth.AuthorizationRequest.HeadersToAdd {
		require.NotEqual(t, "X-BFL-USER", h.Key)
	}
}
