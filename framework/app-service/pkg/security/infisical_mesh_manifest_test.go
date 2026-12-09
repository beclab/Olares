package security

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	netv1 "k8s.io/api/networking/v1"
)

func TestInfisicalVaultMeshRoutesAndCallers(t *testing.T) {
	const root = "../../../infisical/.olares/config/"
	resources, err := renderMeshManifests(t, map[string]any{"bfl": map[string]any{"username": "alice"}},
		root+"cluster/deploy/infisical_mesh.yaml", root+"user/helm-charts/infisical/templates/provider-mesh.yaml")
	if err != nil {
		t.Fatal(err)
	}
	server := resources["Server/infisical-vault"]["spec"].(map[string]any)
	if server["accessPolicy"] != "deny" || server["port"] != 8080 || server["proxyProtocol"] != "HTTP/1" {
		t.Fatalf("Infisical server policy = %v", server)
	}
	for _, tc := range []struct {
		name, route, namespace, app, account string
		paths                                []string
	}{
		{"infisical-user-events", "infisical-user-events", "os-framework", "tapr-sysevent", "tapr-sysevent", []string{"/user/create", "/user/delete"}},
		{"infisical-alice", "infisical-provider-secrets", "user-system-alice", "systemserver", "bytetrade-sys-ops", []string{"/ListSecret", "/RetrieveSecret", "/CreateSecret", "/DeleteSecret", "/UpdateSecret"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var matches []any
			for _, path := range tc.paths {
				matches = append(matches, map[string]any{"method": "POST", "path": map[string]any{"type": "Exact", "value": path}})
			}
			route := resources["HTTPRoute/"+tc.route]["spec"].(map[string]any)
			if !reflect.DeepEqual(route["rules"], []any{map[string]any{"matches": matches}}) {
				t.Fatalf("unexpected Infisical HTTP rules: %v", route)
			}
			identity := resources["MeshTLSAuthentication/"+tc.name]["spec"].(map[string]any)
			if !reflect.DeepEqual(identity["identityRefs"], []any{map[string]any{
				"kind": "ServiceAccount", "namespace": tc.namespace, "name": tc.account,
			}}) {
				t.Fatalf("unexpected Infisical mTLS identity: %v", identity)
			}
			policy := resources["AuthorizationPolicy/"+tc.name]["spec"].(map[string]any)
			if !reflect.DeepEqual(policy["targetRef"], map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": tc.route}) ||
				!reflect.DeepEqual(policy["requiredAuthenticationRefs"], []any{map[string]any{
					"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": tc.name,
				}}) {
				t.Fatalf("unexpected Infisical authorization: %v", policy)
			}
			encoded, err := json.Marshal(resources["NetworkPolicy/"+tc.name])
			if err != nil {
				t.Fatal(err)
			}
			var networkPolicy netv1.NetworkPolicy
			if err := json.Unmarshal(encoded, &networkPolicy); err != nil {
				t.Fatal(err)
			}
			want := []netv1.NetworkPolicyIngressRule{{
				From:  []netv1.NetworkPolicyPeer{platformPeer(tc.namespace, map[string]string{"app": tc.app, platformMeshControlPlaneLabel: "os-mesh"})},
				Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
			}}
			if networkPolicy.Namespace != "os-protected" || !reflect.DeepEqual(networkPolicy.Spec.Ingress, want) {
				t.Fatalf("unexpected Infisical NetworkPolicy: %+v", networkPolicy)
			}
		})
	}
	for _, tenant := range []string{"", "alice.other", strings.Repeat("a", 52)} {
		_, err := renderMeshManifests(t, map[string]any{"bfl": map[string]any{"username": tenant}},
			root+"user/helm-charts/infisical/templates/provider-mesh.yaml")
		if err == nil || !strings.Contains(err.Error(), "requires a valid tenant") {
			t.Fatalf("invalid tenant %q rendered with error %v", tenant, err)
		}
	}
}
