package routecontrol

import (
	"regexp"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func settingsFixture() (*srr.SharedRouteRegistry, EntryBinding) {
	r, b := entryFixture()
	r.Name = "sys-settings"
	r.Spec.HostPatterns = []string{"settings.alice.example.org", "settings.alice.olares.local"}
	r.Spec.Upstream.ServiceName = "settings-service"
	b.Settings[0] = settingsBinding{"infisical", "secrets-grant"}
	b.Settings[1] = settingsBinding{"vault", "vault-grant"}
	return r, b
}

func TestSettingsGateway(t *testing.T) {
	r, b := settingsFixture()
	now := time.Now()
	for i := range b.Settings {
		missing := b
		missing.Settings[i].GrantUID = ""
		_, err := missing.compile(r, now)
		require.Error(t, err)
	}
	p, err := b.compile(r, now)
	require.NoError(t, err)
	owns := access.EntryRoutes{r.Name: r.UID}
	require.True(t, owns.Owns(p.business))
	require.True(t, owns.Owns(p.policy))
	spec := p.policy.Object["spec"].(map[string]any)
	auth := spec["extAuth"].(map[string]any)
	require.Equal(t, false, auth["failOpen"])
	require.Equal(t, "/api/verify/tenants/alice", auth["http"].(map[string]any)["pathOverride"])
	az := spec["authorization"].(map[string]any)
	require.Equal(t, "Deny", az["defaultAction"])
	allow := az["rules"].([]any)[0].(map[string]any)
	require.Equal(t, "Allow", allow["action"])
	require.ElementsMatch(t, []any{map[string]any{"name": "remote-user", "values": []any{"alice"}}, map[string]any{"name": "x-bfl-user", "values": []any{"alice"}}}, allow["principal"].(map[string]any)["headers"])
	rules, _, err := unstructured.NestedSlice(p.business.Object, "spec", "rules")
	require.NoError(t, err)
	require.Len(t, rules, 4)
	deny := rules[3].(map[string]any)
	require.NotContains(t, deny, "backendRefs")
	require.Equal(t, []any{
		map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/admin"}},
		map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/vault"}},
	}, deny["matches"])
	require.Equal(t, "settings-deny", deny["filters"].([]any)[0].(map[string]any)["extensionRef"].(map[string]any)["name"])
	require.Equal(t, "settings-service", rules[0].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)["name"])
	for _, item := range rules[1:3] {
		rule := item.(map[string]any)
		ref := rule["backendRefs"].([]any)[0].(map[string]any)
		filters := rule["filters"].([]any)
		strip := filters[0].(map[string]any)["requestHeaderModifier"].(map[string]any)
		for _, name := range []string{"cookie", "authorization", "x-authorization", "x-http-method-override", "l5d-dst-override"} {
			require.Contains(t, strip["remove"], name)
		}
		peer := strip["set"].([]any)[0].(map[string]any)
		require.Equal(t, "l5d-require-id", peer["name"])
		if ref["name"] == "settings-secrets" {
			require.Equal(t, "os-protected", ref["namespace"])
			require.Equal(t, int64(8080), ref["port"])
			require.Equal(t, "infisical-sa.os-protected.serviceaccount.identity.os-mesh.cluster.local", peer["value"])
		} else {
			require.Equal(t, "settings-vault", ref["name"])
			require.Equal(t, "os-framework", ref["namespace"])
			require.Equal(t, int64(3010), ref["port"])
			require.Equal(t, "bfl-vault.os-framework.serviceaccount.identity.os-mesh.cluster.local", peer["value"])
		}
		require.Contains(t, filters[1].(map[string]any)["responseHeaderModifier"].(map[string]any)["set"], map[string]any{"name": "cache-control", "value": "no-store"})
	}
	// Evaluate the generated API matches independently of the release catalog.
	dispatch := func(method, path, original, content string) string {
		headers := map[string]string{"x-original-url": "https://settings.alice.example.org" + original, "x-original-method": method, "content-type": content}
		matches := func(spec map[string]any, value string) bool {
			pattern := spec["value"].(string)
			if spec["type"] == "RegularExpression" {
				return regexp.MustCompile(pattern).MatchString(value)
			}
			return spec["type"] == "Exact" && pattern == value
		}
		for _, item := range rules[1:3] {
			rule := item.(map[string]any)
			for _, raw := range rule["matches"].([]any) {
				m := raw.(map[string]any)
				ok := m["method"] == method && matches(m["path"].(map[string]any), path)
				for _, header := range m["headers"].([]any) {
					h := header.(map[string]any)
					ok = ok && matches(h, headers[h["name"].(string)])
				}
				if ok {
					return rule["backendRefs"].([]any)[0].(map[string]any)["name"].(string)
				}
			}
		}
		return ""
	}
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		const path = "/admin/secret/my-app"
		require.Equal(t, "settings-secrets", dispatch(method, path, path, "application/json; charset=utf-8"))
		require.Empty(t, dispatch(method, path, path+"?owner=bob", "application/json"))
		if method != "GET" {
			require.Empty(t, dispatch(method, path, path, "text/plain"))
		}
	}
	for _, tc := range []struct{ method, path, want string }{
		{"GET", "/admin/permission/photos", "settings-secrets"}, {"GET", "/vault/trust_device/alice", "settings-vault"},
		{"GET", "/vault/trust_device/bob", ""}, {"POST", "/vault/trust_device/alice", ""}, {"GET", "/admin/secret/a/b", ""},
		{"GET", "/admin/secret/", ""}, {"POST", "/admin/permission/photos", ""}, {"PATCH", "/admin/secret/photos", ""},
		{"POST", "/user/delete", ""}, {"POST", "/callback/delete", ""}, {"POST", "/ListSecret", ""}, {"GET", "/", ""},
	} {
		require.Equal(t, tc.want, dispatch(tc.method, tc.path, tc.path, "application/json"), tc.path)
	}
	require.Empty(t, dispatch("GET", "/admin/secret/photos", "/admin/secret/%70hotos", ""))
	_, err = access.GatewayRelease("sysevent-secret-users")
	require.Error(t, err)
}
