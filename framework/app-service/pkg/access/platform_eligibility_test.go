package access

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlatformRestrictions(t *testing.T) {
	src := map[string]any{"type": "Platform", "namespace": "os-framework", "application": "market", "serviceAccount": "market-sa"}
	def := map[string]any{"allowedSources": []any{src}}
	rules, err := allowedSources(def)
	require.NoError(t, err)
	c := capability{sources: rules}
	who := sourceRule{kind: "Platform", namespace: "os-framework", application: "market", account: "market-sa"}
	require.True(t, c.allows(who))
	require.False(t, capability{}.allows(who))
	who.namespace = "os-gateway"
	require.False(t, c.allows(who))
	for _, ns := range []string{"", "user-space-alice", "os-protected", "os-framework-extra"} {
		src["namespace"] = ns
		_, err = allowedSources(def)
		require.Error(t, err)
	}
	src["namespace"] = "os-framework"
	src["serviceAccount"] = "default"
	_, err = allowedSources(def)
	require.Error(t, err)
}

func TestAmbiguousPlatformRoutes(t *testing.T) {
	for _, tc := range []struct {
		a, b     string
		conflict bool
	}{
		{"^/apps/[a-z]+/status$", "^/apps/abc/[a-z]+$", true},
		{"^/apps/([0-9]+)/status$", "^/apps/abc/[a-z]+$", false},
		{"^/apps/[a-z]+/status$", "^/apps/[a-z]+/info$", false},
		{"^/apps/[a-z]+/status$", "^/apps/[a-z]+$", false},
		{"^/apps/.+$", "^/apps/[a-z]+/status$", true},
		{"^/apps/(abc|ab/c)$", "^/apps/ab/[a-z]+$", true},
		{"^/apps/(?i:info)$", "^/apps/INFO$", true},
	} {
		a := capability{match: HTTPMatch{Method: "GET", PathType: "RegularExpression", Path: tc.a}, sources: map[sourceRule]struct{}{{kind: "Platform"}: {}}}
		b := capability{match: HTTPMatch{Method: "GET", PathType: "RegularExpression", Path: tc.b}}
		require.Equal(t, tc.conflict, a.conflicts(b), tc)
		require.Equal(t, tc.conflict, b.conflicts(a), tc)
	}
}
