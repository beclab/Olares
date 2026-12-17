package access

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func largeSet(n int) ([]any, []string) {
	defs := make([]any, n)
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("read-%d", i)
		defs[i] = map[string]any{"name": names[i], "method": "GET", "path": fmt.Sprintf("/items/%d", i)}
	}
	return defs, names
}

func TestLargeGrantResolution(t *testing.T) {
	defs, names := largeSet(1024)
	set := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"capabilities": defs}}}
	got, err := resolveCapabilities(set, names)
	require.NoError(t, err)
	require.Len(t, got, 1024)
	require.Equal(t, "/items/1023", got[1023].Path)
	for _, list := range [][]string{nil, {"read-1", "read-1"}, {"unknown"}} {
		_, err = resolveCapabilities(set, list)
		require.Error(t, err)
	}
	defs[100] = defs[0]
	_, err = resolveCapabilities(set, names[:1])
	require.Error(t, err)
}

func TestPathCapabilitiesOnly(t *testing.T) {
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"} {
		m, err := parseMatch(map[string]any{"method": method, "path": "/items"})
		require.NoError(t, err)
		require.Equal(t, HTTPMatch{Method: method, Path: "/items"}, m)
		_, err = parseMatch(map[string]any{"method": method})
		require.ErrorIs(t, err, invalidMatch)
	}
	for _, def := range []map[string]any{
		{"method": "CONNECT", "path": "/items"},
		{"method": "CONNECT", "host": "example.org", "port": int64(443)},
		{"method": "GET", "path": "/items", "host": "example.org"},
		{"method": "OPTIONS", "path": "/items", "port": int64(443)},
	} {
		_, err := parseMatch(def)
		require.ErrorIs(t, err, invalidMatch)
	}
}

func TestNativePaths(t *testing.T) {
	for _, tc := range []struct{ kind, path, accept, reject string }{
		{"Exact", "/env", "/env", "/env/private"},
		{"PathPrefix", "/api/apps", "/api/apps/demo", "/api/apps-old"},
		{"RegularExpression", "^/api/apps/[a-z0-9-]+/status$", "/api/apps/demo-1/status", "/api/apps/demo/settings"},
		{"RegularExpression", "^/api/(v1|v2)/[0-9]{1,6}/items/[^/]+$", "/api/v2/123/items/foo", "/api/v2/123/items/foo/bar"},
	} {
		m, err := parseMatch(map[string]any{"method": "GET", "pathType": tc.kind, "path": tc.path})
		require.NoError(t, err)
		kind, value, err := m.GatewayPath()
		require.NoError(t, err)
		require.Equal(t, tc.kind, kind)
		require.Equal(t, tc.path, value)
		if kind == "RegularExpression" {
			re := regexp.MustCompile(value)
			require.True(t, re.MatchString(tc.accept))
			require.False(t, re.MatchString(tc.reject))
		}
	}
	m, err := parseMatch(map[string]any{"method": "GET", "path": "/env"})
	require.NoError(t, err)
	require.Equal(t, HTTPMatch{Method: "GET", Path: "/env"}, m)
	for _, v := range []any{nil, 123, "", "Prefix", "Wildcard", "pathRegex"} {
		_, err := parseMatch(map[string]any{"method": "GET", "path": "/env", "pathType": v})
		require.Error(t, err)
	}
	for _, p := range []string{"^/.*$", "^/a|/b$", "^/[bad$", "^/a\\$", "/a$", "^/a", "^/(?i)foo$", "^/a%2f$", "^/a b$", "^/a(?=b)$", "^/a{12345}$", "^/" + strings.Repeat("x", 510) + "$"} {
		_, _, err := (HTTPMatch{Method: "GET", PathType: "RegularExpression", Path: p}).GatewayPath()
		require.Error(t, err, p)
	}
	for _, m := range []HTTPMatch{{Method: "*", Path: "/x"}, {Method: "GET", Path: "/x/*"}, {Method: "GET", PathType: "PathPrefix", Path: "/a/../x"}, {Method: "GET", PathType: "PathPrefix", Path: "/"}, {Method: "GET", PathType: "Unknown", Path: "/x"}} {
		_, _, err := m.GatewayPath()
		require.Error(t, err)
	}
}
func TestDefaultedSpec(t *testing.T) {
	a := desktopRelease(t).Set
	b := a.DeepCopy()
	b.Object["spec"] = defaultedSpec(a)
	require.NotEqual(t, a.Object, b.Object)
	require.True(t, SameSpec(a, b))
	require.True(t, SameSpec(b, a))
	caps, _, _ := unstructured.NestedSlice(b.Object, "spec", "capabilities")
	for _, v := range []any{"PathPrefix", "RegularExpression", nil, ""} {
		caps[0].(map[string]any)["pathType"] = v
		require.NoError(t, unstructured.SetNestedSlice(b.Object, caps, "spec", "capabilities"))
		require.False(t, SameSpec(a, b))
	}
}
