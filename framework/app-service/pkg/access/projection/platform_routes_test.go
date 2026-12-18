package projection

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func platformRoutes(t *testing.T) []unstructured.Unstructured {
	t.Helper()
	files, err := filepath.Glob("../builtin/*.yaml")
	require.NoError(t, err)
	require.Len(t, files, 10)
	c := access.Catalog{Sets: map[string]*unstructured.Unstructured{}, Policies: map[string]*unstructured.Unstructured{}}
	for _, file := range files {
		b, err := os.ReadFile(file)
		require.NoError(t, err)
		dec := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(b), 4096)
		for {
			u := new(unstructured.Unstructured)
			err := dec.Decode(u)
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			u.SetUID(types.UID(u.GetName()))
			if u.GetKind() == "AppCapabilitySet" {
				c.Sets[u.GetName()] = u
			} else {
				c.Policies[u.GetName()] = u
			}
		}
	}
	var listeners []Listener
	lookup := map[string]Listener{}
	for name, s := range c.Sets {
		target, _, _ := unstructured.NestedStringMap(s.Object, "spec", "target")
		port := map[string]int32{"chart-repo": 82, "appstore-backend": 8080, "authelia": 9091, "api": 6755, "server": 3000, "admin": 3010, "sidecar": 8080}[target["portName"]]
		app := target["service"]
		if app == "infisical-service" {
			app = "infisical"
		}
		if app == "appstore-service" {
			app = "appstore"
		}
		r := access.Receiver{Instance: access.Instance{Namespace: target["namespace"]}, Service: target["service"], PortName: target["portName"], TargetPort: port}
		require.NoError(t, c.CheckSources(s, r), name)
		selector := map[string]string{"app": app}
		if port == 6755 {
			selector = map[string]string{"tier": "app-service"}
		}
		l := Listener{Namespace: r.Namespace, Workload: types.UID(app), Port: port, Selector: selector}
		listeners = append(listeners, l)
		lookup[name] = l
	}
	var grants []Grant
	for name, p := range c.Policies {
		set, _, _ := unstructured.NestedString(p.Object, "spec", "system", "targetRef")
		s := c.Sets[set]
		require.NotNil(t, s, name)
		src, _, _ := unstructured.NestedStringMap(p.Object, "spec", "system", "source")
		var live []access.Instance
		registered := map[types.UID]access.Instance{}
		for _, owner := range []string{"alice", "bob"} {
			i := access.Instance{Namespace: "user-space-" + owner, Owner: owner, NamespaceType: src["namespaceType"], Account: src["serviceAccount"], Application: src["application"], AccountUID: "sa", NamespaceUID: "ns", WorkloadUID: "dep", InstallationUID: types.UID(owner)}
			if i.NamespaceType == "Platform" {
				i.Namespace, i.Owner = src["namespace"], "platform"
				require.NoError(t, unstructured.SetNestedField(p.Object, i.Digest(), "status", "publication", "sourceDigest"))
			}
			live = append(live, i)
			registered[i.InstallationUID] = i
			if i.NamespaceType == "Platform" {
				break
			}
		}
		rel := access.SystemRelease{Set: s, Policy: p}
		matches, callers, err := rel.SystemScope(s, p, registered, live)
		require.NoError(t, err, name)
		require.NotEmpty(t, matches, name)
		require.ElementsMatch(t, live, callers, name)
		for _, caller := range callers {
			for _, m := range matches {
				grants = append(grants, Grant{lookup[set], m, caller.Namespace, caller.Account})
			}
		}
		if src["namespaceType"] == "Platform" {
			replacement := live[0]
			replacement.AccountUID = "new"
			registered[replacement.InstallationUID] = replacement
			_, denied, err := rel.SystemScope(s, p, registered, []access.Instance{replacement})
			require.NoError(t, err)
			require.Empty(t, denied)
			impostor := p.DeepCopy()
			require.NoError(t, unstructured.SetNestedField(impostor.Object, "user-space-alice", "spec", "system", "source", "namespace"))
			_, _, err = (access.SystemRelease{Set: s, Policy: impostor}).SystemScope(s, impostor, registered, live)
			require.Error(t, err)
		}
		revoked := p.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(revoked.Object, "Revoked", "spec", "desiredState"))
		_, gone, err := rel.SystemScope(s, revoked, registered, live)
		require.NoError(t, err)
		require.Empty(t, gone)
	}
	out, err := Mesh(listeners, grants)
	require.NoError(t, err)
	return out
}

func TestPlatformRoutes(t *testing.T) {
	items := platformRoutes(t)
	idx := indexMesh(items)
	found := map[string]int{}
	for _, o := range items {
		if o.GetKind() != "HTTPRoute" {
			continue
		}
		key := o.GetName()
		authz := idx["AuthorizationPolicy/"+key]
		require.NotNil(t, authz)
		spec := authz.Object["spec"].(object)
		require.Equal(t, key, spec["targetRef"].(object)["name"])
		require.Equal(t, []any{object{"group": policyGroup, "kind": "MeshTLSAuthentication", "name": key}}, spec["requiredAuthenticationRefs"])
		authn := idx["MeshTLSAuthentication/"+key]
		refs, _, _ := unstructured.NestedSlice(authn.Object, "spec", "identityRefs")
		var ids []string
		for _, r := range refs {
			v := r.(object)
			ids = append(ids, v["namespace"].(string)+"/"+v["name"].(string))
		}
		m := o.Object["spec"].(object)["rules"].([]any)[0].(object)["matches"].([]any)[0].(object)
		path := m["path"].(object)["value"].(string)
		found[path]++
		if m["method"] == "GET" {
			for prefix, reserved := range map[string]string{"^/app-service/v1/users/(": "admins", "^/app-service/v1/apps/provider-registry/(": "status"} {
				if !strings.HasPrefix(path, prefix) {
					continue
				}
				found[prefix]++
				base := prefix[1 : len(prefix)-1]
				match := regexp.MustCompile(path)
				for _, value := range []string{reserved[:len(reserved)-1], reserved + "s", reserved + "-app", "a-1", "alice", "st-at"} {
					require.True(t, match.MatchString(base+value), value)
				}
				for _, value := range []string{reserved, "", "-bad", "bad-", "a/b"} {
					require.False(t, match.MatchString(base+value), value)
				}
			}
		}
		switch path {
		case "^/api/verify/tenants/[a-z0-9]([-a-z0-9]*[a-z0-9])?$":
			require.Equal(t, []string{"os-gateway/app-gateway-proxy"}, ids)
		case "/api/verify":
			expected := []string{"os-gateway/app-gateway-proxy"}
			if m["method"] == "GET" {
				expected = append(expected, "os-framework/bfl-vault")
			}
			require.ElementsMatch(t, expected, ids)
		case "/api/secondfactor/totp/identity/bind":
			require.Equal(t, "POST", m["method"])
			require.Equal(t, []string{"os-framework/bfl-vault"}, ids)
		case "/api/reset/alice/password":
			for _, id := range ids {
				require.Contains(t, id, "user-space-alice/")
			}
		case "/app-store/api/v2/market/data":
			owner := m["headers"].([]any)[0].(object)["value"].(string)
			require.Equal(t, []string{"user-space-" + owner + "/system-frontend"}, ids)
		case "^/admin/permission/[a-z0-9][a-z0-9-]*$", "^/admin/secret/[a-z0-9][a-z0-9-]*$", "^/vault/trust_device/[a-z0-9]([-a-z0-9]*[a-z0-9])?$":
			require.Equal(t, []string{"os-gateway/app-gateway-proxy"}, ids)
		case "/vault/trust_device/alice", "/vault/trust_device/bob":
			owner := strings.TrimPrefix(path, "/vault/trust_device/")
			require.Equal(t, "Exact", m["path"].(object)["type"])
			require.Equal(t, owner, o.GetAnnotations()[tenantAnnotation])
			require.ElementsMatch(t, []string{"os-gateway/app-gateway-proxy", "user-space-" + owner + "/system-frontend"}, ids)
		case "/callback/delete", "/user/create", "/user/delete":
			require.Equal(t, "POST", m["method"])
			require.Equal(t, []string{"os-framework/tapr-sysevent"}, ids)
		case "/RetrieveSecret", "/ListSecret":
			require.ElementsMatch(t, []string{"os-protected/integration", "user-space-alice/system-frontend", "user-space-bob/system-frontend"}, ids)
		case "/CreateSecret", "/UpdateSecret", "/DeleteSecret":
			require.ElementsMatch(t, []string{"user-space-alice/system-frontend", "user-space-bob/system-frontend"}, ids)
		case "/app-store/api/v2/apps/open":
			require.Equal(t, []string{"os-gateway/app-gateway-proxy"}, ids)
		case marketCancel:
			require.Equal(t, []string{"os-framework/market-sa"}, ids)
			require.Equal(t, []any{object{"type": "Exact", "name": "type", "value": "operate"}}, m["queryParams"])
		case "^/static-index\\.yaml$":
			require.Equal(t, []string{"os-framework/app-service-runtime"}, ids)
		}
	}
	require.Equal(t, 1, found["^/app-service/v1/users/("])
	require.Equal(t, 1, found["^/app-service/v1/apps/provider-registry/("])
	require.Equal(t, 7, found["^/api/verify/tenants/[a-z0-9]([-a-z0-9]*[a-z0-9])?$"])
	require.Equal(t, 7, found["/api/verify"])
	require.Equal(t, 2, found["/app-store/api/v2/market/data"])
	require.Equal(t, 4, found["^/admin/secret/[a-z0-9][a-z0-9-]*$"])
	for _, p := range []string{"^/admin/permission/[a-z0-9][a-z0-9-]*$", "^/vault/trust_device/[a-z0-9]([-a-z0-9]*[a-z0-9])?$", "/user/create", "/user/delete", "/callback/delete", "/RetrieveSecret", "/ListSecret", "/CreateSecret", "/DeleteSecret", "/UpdateSecret"} {
		require.Equal(t, 1, found[p], p)
	}
	for _, p := range []string{marketCancel, "/vault/trust_device/alice", "/vault/trust_device/bob", "/api/reset/alice/password", "/app-store/api/v2/apps/open", "/api/secondfactor/totp/identity/bind", "^/static-index\\.yaml$"} {
		require.Equal(t, 1, found[p], p)
	}
}

func TestVaultDeviceGrantWithdrawal(t *testing.T) {
	l := Listener{Namespace: "os-framework", Workload: "vault", Port: 3010, Selector: map[string]string{"app": "vault-server"}}
	m := access.HTTPMatch{Method: "GET", PathType: "RegularExpression", Path: tenantDevices}
	desktop := Grant{l, m, "user-space-alice", "system-frontend"}
	gateway := Grant{l, m, "os-gateway", "app-gateway-proxy"}
	for _, grant := range []Grant{desktop, gateway} {
		items, err := Mesh([]Listener{l}, []Grant{grant})
		require.NoError(t, err)
		objects := indexMesh(items)
		require.Len(t, objects, 4)
		refs, _, err := unstructured.NestedSlice(objects["MeshTLSAuthentication/"+grant.routeName()].Object, "spec", "identityRefs")
		require.NoError(t, err)
		require.Equal(t, []any{object{"kind": "ServiceAccount", "namespace": grant.Namespace, "name": grant.Account}}, refs)
	}
}
