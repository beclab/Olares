package security

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
)

func TestFullMeshIgnoresLegacyHelmValues(t *testing.T) {
	values := map[string]any{"appServiceAPI": map[string]any{"tenants": []string{"alice"}}}
	files := []string{appServiceCharts + "appservice_deploy.yaml", appServiceCharts + "appservice_api_guard.yaml"}
	fresh, err := renderMeshManifests(t, values, files...)
	if err != nil {
		t.Fatal(err)
	}
	values["fullHTTPMesh"] = false
	values["prepareTenantActivationMesh"] = true
	values["appServiceAPIMesh"] = map[string]any{"prepare": true, "activate": true}
	upgraded, err := renderMeshManifests(t, values, files...)
	if err != nil {
		t.Fatal(err)
	}
	// The offline renderer generates a fresh NATS password for each render.
	delete(fresh, "Secret/app-service-nats-secret")
	delete(upgraded, "Secret/app-service-nats-secret")
	if fresh["Server/app-service-api"] == nil || !reflect.DeepEqual(fresh, upgraded) {
		t.Fatal("legacy Helm options changed the fixed policy preparation behavior")
	}
}

func TestFullMeshPreservesReleaseDeviceInventoryRead(t *testing.T) {
	docs, err := renderMeshManifests(t, map[string]any{
		"appServiceAPI": map[string]any{"tenants": []string{"alice", "bob"}},
	}, appServiceCharts+"appservice_api_guard.yaml")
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

func TestClusterDeployTemplatesLeavePolicyInputsToTheController(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	oldInputs := regexp.MustCompile(`\b(appServiceAPI|appServiceAPIMesh|marketBackendMTLS|filesBackendHTTPMesh|vaultRPCPostOnly|taprHTTPMesh|authBackendHTTPMesh|fullHTTPMesh|prepareTenantActivationMesh)\b`)
	npKind := regexp.MustCompile(`(?m)^\s*kind:\s*NetworkPolicy\s*$`)
	templates, err := filepath.Glob(filepath.Join(root, "*", "*", ".olares", "config", "cluster", "deploy", "*.yaml"))
	if err != nil || len(templates) == 0 {
		t.Fatal("no deploy templates inspected", err)
	}
	for _, file := range templates {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if npKind.Match(data) {
			t.Errorf("Helm deployment declares a transport policy: %s", file)
		}
		if oldInputs.Match(data) {
			t.Errorf("retired policy input in %s", file)
		}
	}
}
