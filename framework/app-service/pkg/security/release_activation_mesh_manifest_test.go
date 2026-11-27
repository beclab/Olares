package security

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
)

const (
	launcherCharts   = "../../../bfl/.olares/config/launcher/templates/"
	systemCharts     = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/"
	vaultCharts      = "../../../vault/.olares/config/cluster/deploy/"
	appServiceCharts = "../../.olares/config/cluster/deploy/"
	userCharts       = "../../../../apps/.olares/config/user/helm-charts/"
	authCharts       = "../../../authelia/.olares/config/user/helm-charts/auth/templates/"
)

func TestReleaseActivationMeshPolicyPreparation(t *testing.T) {
	sharedFiles := []string{vaultCharts + "vault_rpc_mesh.yaml", appServiceCharts + "appservice_activation_mesh.yaml"}
	tenantFiles := []string{launcherCharts + "bfl-api-mtls.yaml", launcherCharts + "bfl-app-list-mtls.yaml",
		launcherCharts + "bfl-vault-rpc-mtls.yaml", systemCharts + "activation-mesh.yaml"}
	legacy := renderReleaseActivation(t, "os-framework", "alice", false, sharedFiles...)
	if len(legacy) != 0 {
		t.Fatalf("legacy cluster acquired new mesh objects: %v", legacy)
	}
	legacy = renderReleaseActivation(t, "user-space-alice", "alice", false, tenantFiles...)
	if len(legacy) != 0 {
		t.Fatalf("legacy tenant acquired new mesh objects: %v", legacy)
	}
	shared := renderReleaseActivation(t, "os-framework", "alice", true, sharedFiles...)
	servers := []struct {
		name string
		port int64
		gate string
	}{
		{"vault-public-rpc", 3000, "traffic.olares.io/vault-rpc-mtls"},
		{"app-service-api", 6755, "traffic.olares.io/app-service-api-mtls"},
	}
	for _, server := range servers {
		doc := releaseActivationObject(t, shared, "os-framework", "Server", server.name)
		if doc["port"] != server.port || doc["accessPolicy"] != "deny" ||
			doc["podSelector"].(map[string]any)["matchLabels"].(map[string]any)[server.gate] != "required" {
			t.Fatalf("unexpected Server %s: %v", server.name, doc)
		}
	}
	vault := releaseActivationObject(t, shared, "os-framework", "HTTPRoute", "vault-public-rpc")
	exactRPC := []any{
		map[string]any{"path": map[string]any{"type": "Exact", "value": "/server"}},
		map[string]any{"path": map[string]any{"type": "Exact", "value": "/server/"}},
	}
	if matches := vault["rules"].([]any)[0].(map[string]any)["matches"]; !reflect.DeepEqual(matches, exactRPC) {
		t.Fatalf("Vault scope widened: %v", matches)
	}

	for _, tenant := range []string{"alice", "bob"} {
		t.Run(tenant, func(t *testing.T) {
			space, system := "user-space-"+tenant, "user-system-"+tenant
			docs := renderReleaseActivation(t, space, tenant, true, tenantFiles...)
			for _, grant := range []struct{ namespace, name, route, sa, saNamespace string }{
				{"os-framework", "vault-rpc-" + tenant, "vault-public-rpc", "bytetrade-sys-ops", system},
				{"os-framework", "bfl-list-" + tenant, "bfl-list-" + tenant, "bytetrade-sys-ops", system},
				{system, "activation-password", "activation-password", "bytetrade-controller", space},
			} {
				auth := releaseActivationObject(t, docs, grant.namespace, "MeshTLSAuthentication", grant.name)
				want := []any{map[string]any{"kind": "ServiceAccount", "name": grant.sa, "namespace": grant.saNamespace}}
				if !reflect.DeepEqual(auth["identityRefs"], want) || auth["identities"] != nil {
					t.Fatalf("invalid identities for %s: %v", grant.name, auth)
				}
				policy := releaseActivationObject(t, docs, grant.namespace, "AuthorizationPolicy", grant.name)
				wantTarget := map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": grant.route}
				wantRefs := []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": grant.name}}
				if !reflect.DeepEqual(policy["targetRef"], wantTarget) ||
					!reflect.DeepEqual(policy["requiredAuthenticationRefs"], wantRefs) {
					t.Fatalf("invalid grant for %s: %v", grant.name, policy)
				}
			}
			for _, match := range []struct{ namespace, name, method, path string }{
				{"os-framework", "bfl-list-" + tenant, "GET", "/app-service/v1/user-apps/" + tenant},
				{system, "activation-password", "POST", "/api/reset/" + tenant + "/password"},
			} {
				spec := releaseActivationObject(t, docs, match.namespace, "HTTPRoute", match.name)
				want := []any{map[string]any{"matches": []any{map[string]any{
					"method": match.method,
					"path":   map[string]any{"type": "Exact", "value": match.path},
				}}}}
				if !reflect.DeepEqual(spec["rules"], want) {
					t.Fatalf("unexpected scope for %s: %v", match.name, spec)
				}
			}
		})
	}
	if _, err := renderReleaseActivationChart(t, "user-space-bob", "alice", true, tenantFiles...); err == nil {
		t.Fatal("rendered Alice's grants in Bob's launcher")
	}
}

func TestReleaseActivationMeshTransports(t *testing.T) {
	tenantFiles := []string{
		launcherCharts + "bfl_deploy.yaml", systemCharts + "systemserver_deploy.yaml",
		userCharts + "wizard/templates/wizard_deploy.yaml", userCharts + "system-apps/templates/olares-app.yaml",
		authCharts + "auth_deploy.yaml",
	}
	for _, prepare := range []bool{false, true} {
		tenant := renderReleaseActivation(t, "user-space-alice", "alice", prepare, tenantFiles...)
		shared := renderReleaseActivation(t, "os-framework", "alice", prepare,
			vaultCharts+"vault_server_deploy.yaml", appServiceCharts+"appservice_deploy.yaml")
		for _, workload := range []struct {
			docs                           activationObjects
			namespace, kind, name, account string
		}{
			{tenant, "user-space-alice", "StatefulSet", "bfl", "bytetrade-controller"},
			{tenant, "user-system-alice", "Deployment", "system-server", "bytetrade-sys-ops"},
			{tenant, "user-space-alice", "Deployment", "wizard", "bfl-wizard"},
			{tenant, "user-space-alice", "Deployment", "authelia-deployment", "bfl-login"},
			{tenant, "user-space-alice", "Deployment", "olares-app-deployment", "system-frontend"},
			{shared, "os-framework", "Deployment", "vault-server", "bfl-vault"},
			{shared, "os-framework", "StatefulSet", "app-service", "os-internal"},
		} {
			spec := releaseActivationObject(t, workload.docs, workload.namespace, workload.kind, workload.name)
			injection, _, _ := unstructured.NestedString(spec, "template", "metadata", "annotations", "linkerd.io/inject")
			policy, _, _ := unstructured.NestedString(spec, "template", "metadata", "annotations", "config.linkerd.io/default-inbound-policy")
			account, _, _ := unstructured.NestedString(spec, "template", "spec", "serviceAccountName")
			if (injection == "enabled") != prepare || (prepare && account != workload.account) || policy == "deny" {
				t.Fatalf("unexpected preparation state for %s: injection=%s account=%s policy=%s", workload.name, injection, account, policy)
			}
			labels, _, _ := unstructured.NestedStringMap(spec, "template", "metadata", "labels")
			for _, value := range labels {
				if value == "required" {
					t.Fatalf("preparation selected strict policy on %s: %v", workload.name, labels)
				}
			}
		}
		service := releaseActivationObject(t, tenant, "user-space-alice", "Service", "bfl")
		api := service["ports"].([]any)[0].(map[string]any)
		if api["name"] != "api" || api["port"] != int64(80) || api["targetPort"] != int64(8080) {
			t.Fatalf("unexpected BFL Service api port: %v", api)
		}
		for _, name := range []string{"wizard", "olares-app-deployment"} {
			spec := releaseActivationObject(t, tenant, "user-space-alice", "Deployment", name)
			containers, _, _ := unstructured.NestedSlice(spec, "template", "spec", "containers")
			found := false
			for _, raw := range containers {
				container := raw.(map[string]any)
				envs, _, _ := unstructured.NestedSlice(container, "env")
				for _, raw := range envs {
					env := raw.(map[string]any)
					if env["name"] == "apiServerURL" {
						found = true
						if env["value"] != "http://bfl.user-space-alice:80" {
							t.Fatalf("%s calls the wrong BFL Service port: %v", name, env)
						}
					}
				}
			}
			if !found {
				t.Fatalf("%s has no BFL URL", name)
			}
		}
	}
}

type activationObjects map[string]unstructured.Unstructured

func releaseActivationObject(t *testing.T, docs activationObjects, namespace, kind, name string) map[string]any {
	t.Helper()
	doc, found := docs[namespace+"/"+kind+"/"+name]
	if !found {
		t.Fatalf("missing %s %s/%s", kind, namespace, name)
	}
	spec, _, _ := unstructured.NestedMap(doc.Object, "spec")
	return spec
}

func renderReleaseActivation(t *testing.T, namespace, tenant string, prepare bool, files ...string) activationObjects {
	t.Helper()
	rendered, err := renderReleaseActivationChart(t, namespace, tenant, prepare, files...)
	return decodeActivationObjects(t, rendered, err)
}

func decodeActivationObjects(t *testing.T, rendered map[string]string, err error) activationObjects {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	docs := make(activationObjects)
	for name, manifest := range rendered {
		decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewBufferString(manifest), 4096)
		for {
			var obj unstructured.Unstructured
			err := decoder.Decode(&obj)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if obj.GetKind() != "" {
				key := obj.GetNamespace() + "/" + obj.GetKind() + "/" + obj.GetName()
				if _, exists := docs[key]; exists {
					t.Fatalf("duplicate object %s", key)
				}
				docs[key] = obj
			}
		}
	}
	return docs
}

func renderReleaseActivationChart(t *testing.T, namespace, tenant string, prepare bool, files ...string) (map[string]string, error) {
	t.Helper()
	return renderActivationChart(t, namespace, tenant, prepare, false, nil, files...)
}

func renderActivationChart(t *testing.T, namespace, tenant string, prepare, enforceVault bool, provider engine.ClientProvider, files ...string) (map[string]string, error) {
	t.Helper()
	testChart := &chart.Chart{Metadata: &chart.Metadata{Name: "activation-mesh", Version: "0.1.0"}}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		testChart.Templates = append(testChart.Templates, &chart.File{Name: "templates/" + filepath.Base(file), Data: data})
	}
	values := map[string]any{
		"prepareTenantActivationMesh": prepare,
		"enforceVaultRPCMesh":         enforceVault,
		"bfl":                         map[string]any{"username": tenant, "prepareAPIMesh": prepare},
		"userspace":                   map[string]any{"userData": "/olares"},
		"os":                          map[string]any{"dashboard": map[string]any{}},
		"cluster":                     map[string]any{"arch": "arm64"},
	}
	renderValues, err := chartutil.ToRenderValues(testChart, values, chartutil.ReleaseOptions{Name: "activation", Namespace: namespace}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if provider != nil {
		return engine.RenderWithClientProvider(testChart, renderValues, provider)
	}
	return engine.Render(testChart, renderValues)
}

type activationClientProvider struct {
	dynamic.Interface
}

func (p activationClientProvider) GetClientFor(apiVersion, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return nil, false, err
	}
	switch kind {
	case "ConfigMap", "Namespace", "Pod", "Deployment", "HTTPRoute", "AuthorizationPolicy", "MeshTLSAuthentication", "ValidatingAdmissionPolicyBinding", "Secret":
		plural := strings.ToLower(kind) + "s"
		if kind == "AuthorizationPolicy" {
			plural = "authorizationpolicies"
		}
		return p.Resource(gv.WithResource(plural)), kind != "Namespace" && kind != "ValidatingAdmissionPolicyBinding", nil
	default:
		return nil, false, fmt.Errorf("unexpected lookup for %s %s", apiVersion, kind)
	}
}

func TestReleaseVaultRPCEnforcementGate(t *testing.T) {
	const policyTemplate = vaultCharts + "vault_rpc_mesh.yaml"
	const deployTemplate = vaultCharts + "vault_server_deploy.yaml"
	for _, tc := range []struct{ test, wantError string }{
		{"ready", ""},
		{"no preparation", "requires tenant activation mesh preparation"},
		{"no admission guard", "admission guard must be installed"},
		{"stale route", "HTTPRoute has not been accepted"},
		{"no caller", "requires at least one prepared tenant caller"},
		{"wrong identity", "grant for user-system-alice is missing or invalid"},
		{"no proxy", "caller user-system-alice/system-server has no ready Linkerd proxy"},
	} {
		t.Run(tc.test, func(t *testing.T) {
			grant := renderReleaseActivation(t, "user-space-alice", "alice", true, launcherCharts+"bfl-vault-rpc-mtls.yaml")
			auth := grant["os-framework/MeshTLSAuthentication/vault-rpc-alice"]
			policy := grant["os-framework/AuthorizationPolicy/vault-rpc-alice"]
			if tc.test == "wrong identity" {
				if err := unstructured.SetNestedField(auth.Object, []any{map[string]any{
					"kind": "ServiceAccount", "name": "bytetrade-sys-ops", "namespace": "user-system-bob",
				}}, "spec", "identityRefs"); err != nil {
					t.Fatal(err)
				}
			}

			binding := activationFixture("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding", "", "vault-rpc-linkerd-proxy", map[string]any{
				"spec": map[string]any{"policyName": "vault-rpc-linkerd-proxy", "validationActions": []any{"Deny"}},
			})
			route := activationFixture("gateway.networking.k8s.io/v1", "HTTPRoute", "os-framework", "vault-public-rpc", map[string]any{
				"status": map[string]any{"parents": []any{map[string]any{
					"controllerName": "linkerd.io/policy-controller",
					"parentRef":      map[string]any{"name": "vault-public-rpc", "group": "policy.linkerd.io", "kind": "Server"},
					"conditions":     []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}},
				}}},
			})
			route.SetGeneration(2)
			if tc.test == "stale route" {
				route.SetGeneration(3)
			}
			objects := []runtime.Object{&auth, &policy, route,
				activationFixture("v1", "Namespace", "", "user-system-alice", nil),
				activationFixture("v1", "Namespace", "", "user-system-bob", nil),
			}
			if tc.test != "no admission guard" {
				objects = append(objects, binding)
			}
			if tc.test != "no caller" {
				objects = append(objects, activationFixture("apps/v1", "Deployment", "user-system-alice", "system-server", nil))
			}
			if tc.test != "no proxy" {
				pod := activationFixture("v1", "Pod", "user-system-alice", "system-server-0", map[string]any{
					"spec":   map[string]any{"serviceAccountName": "bytetrade-sys-ops"},
					"status": map[string]any{"initContainerStatuses": []any{map[string]any{"name": "linkerd-proxy", "ready": true}}},
				})
				pod.SetLabels(map[string]string{"app": "systemserver", "linkerd.io/control-plane-ns": "os-mesh"})
				objects = append(objects, pod)
			}
			listKinds := map[schema.GroupVersionResource]string{
				{Version: "v1", Resource: "namespaces"}: "NamespaceList",
				{Version: "v1", Resource: "pods"}:       "PodList",
			}
			client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, objects...)
			rendered, err := renderActivationChart(t, "os-framework", "alice", tc.test != "no preparation", true,
				activationClientProvider{client}, policyTemplate, deployTemplate)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("enforcement was not gated by %q: %v", tc.wantError, err)
				}
				return
			}
			docs := decodeActivationObjects(t, rendered, err)
			vault := releaseActivationObject(t, docs, "os-framework", "Deployment", "vault-server")
			label, _, _ := unstructured.NestedString(vault, "template", "metadata", "labels", "traffic.olares.io/vault-rpc-mtls")
			if label != "required" {
				t.Fatal("Vault pod does not select the strict Server")
			}
		})
	}
}

func activationFixture(apiVersion, kind, namespace, name string, fields map[string]any) *unstructured.Unstructured {
	if fields == nil {
		fields = make(map[string]any)
	}
	obj := &unstructured.Unstructured{Object: fields}
	obj.SetAPIVersion(apiVersion)
	obj.SetKind(kind)
	obj.SetName(name)
	obj.SetNamespace(namespace)
	return obj
}

func TestReleaseLauncherInheritsMeshPreparationFromSharedChart(t *testing.T) {
	const markerName = "prepare-tenant-activation-mesh"
	for _, rootPrepared := range []bool{false, true} {
		var objects []runtime.Object
		if rootPrepared {
			objects = append(objects, activationFixture("v1", "ConfigMap", "os-framework", markerName, nil))
		}
		provider := activationClientProvider{fake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)}
		rendered, err := renderActivationChart(t, "user-space-alice", "alice", false, false, provider,
			launcherCharts+"bfl_deploy.yaml", launcherCharts+"bfl-vault-rpc-mtls.yaml")
		docs := decodeActivationObjects(t, rendered, err)
		bfl := releaseActivationObject(t, docs, "user-space-alice", "StatefulSet", "bfl")
		proxy, _, _ := unstructured.NestedString(bfl, "template", "metadata", "annotations", "linkerd.io/inject")
		_, grant := docs["os-framework/AuthorizationPolicy/vault-rpc-alice"]
		_, activationLabel, _ := unstructured.NestedString(bfl, "template", "metadata", "labels", "traffic.olares.io/bfl-api-mtls")
		if (proxy == "enabled") != rootPrepared || grant != rootPrepared || activationLabel {
			t.Fatalf("launcher did not follow preparation marker: proxy=%s grant=%t strict=%t", proxy, grant, activationLabel)
		}
	}
}
