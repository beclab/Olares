package security

import (
	"reflect"
	"testing"
)

func TestFullMeshDoesNotRenderCompetingStagedAPIPolicies(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		values := map[string]any{
			"prepareTenantActivationMesh": true,
			"appServiceAPIMesh": map[string]any{
				"prepare": true, "tenants": []string{"alice"},
			},
		}
		if explicit {
			values["fullHTTPMesh"] = true
		}
		docs, err := renderMeshManifests(t, values,
			appServiceCharts+"appservice_activation_mesh.yaml",
			appServiceCharts+"appservice_activation_grants.yaml",
			appServiceCharts+"appservice_api_mesh.yaml",
		)
		if err != nil {
			t.Fatal(err)
		}
		if docs["Server/app-service-api"] == nil {
			t.Fatal("missing full API policy")
		}
		if docs["ConfigMap/prepare-tenant-activation-mesh"] != nil {
			t.Fatal("full mesh must not activate the staged preparation controller")
		}
	}
}

func TestFullMeshPreservesReleaseDeviceInventoryRead(t *testing.T) {
	docs, err := renderMeshManifests(t, map[string]any{
		"appServiceAPIMesh": map[string]any{"prepare": true, "tenants": []string{"alice", "bob"}},
	}, appServiceCharts+"appservice_api_mesh.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"alice", "bob"} {
		name := "settings-device-inventory-" + tenant
		route := docs["HTTPRoute/"+name]["spec"].(map[string]any)
		want := []any{map[string]any{"matches": []any{map[string]any{
			"method":  "GET",
			"path":    map[string]any{"type": "Exact", "value": "/app-service/v1/hardware/device-inventory"},
			"headers": []any{map[string]any{"name": "X-Bfl-User", "value": tenant, "type": "Exact"}},
		}}}}
		if !reflect.DeepEqual(route["rules"], want) {
			t.Fatalf("device inventory read lost its method, path or tenant boundary: %v", route["rules"])
		}
		auth := docs["MeshTLSAuthentication/"+name]["spec"].(map[string]any)
		identities := []any{map[string]any{
			"kind": "ServiceAccount", "name": "bytetrade-sys-ops", "namespace": "user-system-" + tenant,
		}}
		if !reflect.DeepEqual(auth["identityRefs"], identities) || auth["identities"] != nil {
			t.Fatalf("device inventory read grants another tenant: %v", auth)
		}
	}
}
