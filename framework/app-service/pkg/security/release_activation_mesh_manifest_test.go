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
	return renderActivationChartWithFlags(t, namespace, tenant, prepare, enforceVault, false, provider, files...)
}

func renderActivationChartWithFlags(t *testing.T, namespace, tenant string, prepare, enforceVault, enforceBFL bool, provider engine.ClientProvider, files ...string) (map[string]string, error) {
	t.Helper()
	testChart := &chart.Chart{Metadata: &chart.Metadata{Name: "activation-mesh", Version: "0.1.0"}}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		testChart.Templates = append(testChart.Templates, &chart.File{Name: "templates/" + filepath.Base(file), Data: data})
		addL4ReleaseFile(t, testChart, file)
	}
	values := map[string]any{
		"fullHTTPMesh":                false,
		"prepareTenantActivationMesh": prepare,
		"enforceVaultRPCMesh":         enforceVault,
		"bfl":                         map[string]any{"username": tenant, "prepareAPIMesh": prepare, "enforceAPIMesh": enforceBFL, "enforceActivationVaultMesh": enforceVault},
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

func addL4ReleaseFile(t *testing.T, c *chart.Chart, template string) {
	t.Helper()
	if filepath.Base(template) != "bfl_deploy.yaml" {
		return
	}
	manifest, err := os.ReadFile("../../../l4-bfl-proxy/.olares/Olares.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.Files = append(c.Files, &chart.File{Name: "l4-proxy-release.yaml", Data: manifest})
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
	case "ConfigMap", "StatefulSet", "Namespace", "Pod", "Deployment", "HTTPRoute", "AuthorizationPolicy", "MeshTLSAuthentication", "ValidatingAdmissionPolicyBinding", "Secret":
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

func TestReleaseBFLAPICutover(t *testing.T) {
	const space = "user-space-alice"
	const system = "user-system-alice"
	files := []string{launcherCharts + "_helpers.tpl", launcherCharts + "bfl-api-mtls.yaml", launcherCharts + "bfl_deploy.yaml"}
	docs := renderReleaseActivation(t, space, "alice", true, files...)
	for _, scenario := range []struct{ name, errorText string }{
		{"ready", ""},
		{"prepare required", "requires tenant activation mesh preparation"},
		{"missing guard", "admission guard must be installed"},
		{"stale route", "has not accepted BFL route"},
		{"missing TAPR", "tapr-images has no ready meshed pod"},
		{"wrong identity", "is not ready"},
		{"wrong scope", "scope is not ready"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var objects []runtime.Object
			for _, obj := range docs {
				copy := obj.DeepCopy()
				switch copy.GetKind() {
				case "HTTPRoute":
					copy.SetGeneration(2)
					if scenario.name == "stale route" && copy.GetName() == "bfl-api-frontend-apps" {
						copy.SetGeneration(3)
					}
					if scenario.name == "wrong scope" && copy.GetName() == "bfl-api-tapr-policy-write" {
						copy.Object["spec"].(map[string]any)["rules"] = []any{map[string]any{"matches": []any{}}}
					}
					copy.Object["status"] = map[string]any{"parents": []any{map[string]any{
						"controllerName": "linkerd.io/policy-controller",
						"parentRef":      map[string]any{"name": "bfl-api", "group": "policy.linkerd.io", "kind": "Server"},
						"conditions":     []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}},
					}}}
				case "MeshTLSAuthentication":
					if scenario.name == "wrong identity" && copy.GetName() == "bfl-api-cert-refresh" {
						copy.Object["spec"] = map[string]any{"identityRefs": []any{
							map[string]any{"kind": "ServiceAccount", "name": "default", "namespace": space},
						}}
					}
				case "AuthorizationPolicy", "StatefulSet":
				default:
					continue
				}
				objects = append(objects, copy)
			}
			if scenario.name != "missing guard" {
				objects = append(objects, activationFixture("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding", "", "bfl-api-linkerd-proxy",
					map[string]any{"spec": map[string]any{"policyName": "bfl-api-linkerd-proxy", "validationActions": []any{"Deny"}}}))
			}
			for _, caller := range []struct{ namespace, label, workload, account string }{
				{space, "tier", "bfl", "bytetrade-controller"},
				{space, "app", "olares-app", "system-frontend"},
				{space, "app", "authelia", "bfl-login"},
				{system, "app", "systemserver", "bytetrade-sys-ops"},
				{system, "app", "tapr-images", "tapr-images"},
				{"os-framework", "app", "vault-server", "bfl-vault"},
			} {
				if scenario.name == "missing TAPR" && caller.workload == "tapr-images" {
					continue
				}
				pod := activationFixture("v1", "Pod", caller.namespace, caller.workload+"-0", map[string]any{
					"spec": map[string]any{"serviceAccountName": caller.account},
					"status": map[string]any{
						"conditions":            []any{map[string]any{"type": "Ready", "status": "True"}},
						"initContainerStatuses": []any{map[string]any{"name": "linkerd-proxy", "ready": true}},
					},
				})
				pod.SetLabels(map[string]string{caller.label: caller.workload, "linkerd.io/control-plane-ns": "os-mesh"})
				objects = append(objects, pod)
			}
			listKinds := map[schema.GroupVersionResource]string{{Version: "v1", Resource: "pods"}: "PodList"}
			provider := activationClientProvider{fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, objects...)}
			rendered, err := renderActivationChartWithFlags(t, space, "alice", scenario.name != "prepare required", false, true, provider, files...)
			if scenario.errorText != "" {
				if err == nil || !strings.Contains(err.Error(), scenario.errorText) {
					t.Fatalf("cutover did not require %q: %v", scenario.errorText, err)
				}
				return
			}
			strict := decodeActivationObjects(t, rendered, err)
			key := space + "/StatefulSet/bfl"
			before, after := docs[key], strict[key]
			if !reflect.DeepEqual(before.GetAnnotations(), after.GetAnnotations()) {
				t.Fatal("cutover changed persisted launcher storage allocations")
			}
			labels, _, _ := unstructured.NestedStringMap(after.Object, "spec", "template", "metadata", "labels")
			if labels["traffic.olares.io/bfl-api-mtls"] != "required" {
				t.Fatal("strict BFL pod does not select the default-deny Server")
			}
			rollback, err := renderActivationChartWithFlags(t, space, "alice", true, false, false, provider, files...)
			rolledBack := decodeActivationObjects(t, rollback, err)[key]
			labels, _, _ = unstructured.NestedStringMap(rolledBack.Object, "spec", "template", "metadata", "labels")
			if labels["traffic.olares.io/bfl-api-mtls"] != "" || !reflect.DeepEqual(before.GetAnnotations(), rolledBack.GetAnnotations()) {
				t.Fatal("rollback should leave policies staged and retain storage")
			}
		})
	}
}

func TestReleaseTenantVaultCutoverDoesNotSelectOtherSystemServerPorts(t *testing.T) {
	const space = "user-space-alice"
	const system = "user-system-alice"
	files := []string{systemCharts + "activation-mesh.yaml", systemCharts + "activation-vault-cutover.yaml", systemCharts + "systemserver_deploy.yaml"}
	prepared := renderReleaseActivation(t, space, "alice", true, files...)
	for _, name := range []string{"HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		releaseActivationObject(t, prepared, system, name, "activation-vault")
	}
	for _, fixture := range []struct{ name, expectedError string }{
		{"ready", ""},
		{"unmeshed caller", "missing its ready Linkerd proxy"},
		{"stale route", "has not accepted the tenant Vault route"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			route := prepared[system+"/HTTPRoute/activation-vault"]
			route = *route.DeepCopy()
			route.SetGeneration(2)
			if fixture.name == "stale route" {
				route.SetGeneration(3)
			}
			route.Object["status"] = map[string]any{"parents": []any{map[string]any{
				"controllerName": "linkerd.io/policy-controller",
				"parentRef":      map[string]any{"name": "systemserver-existing-3000", "group": "policy.linkerd.io", "kind": "Server"},
				"conditions":     []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}},
			}}}
			auth := prepared[system+"/MeshTLSAuthentication/activation-vault"]
			policy := prepared[system+"/AuthorizationPolicy/activation-vault"]
			binding := activationFixture("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding", "", "tenant-vault-linkerd-proxy",
				map[string]any{"spec": map[string]any{"policyName": "tenant-vault-linkerd-proxy", "validationActions": []any{"Deny"}}})
			pod := activationFixture("v1", "Pod", space, "olares-app-0", map[string]any{
				"spec": map[string]any{"serviceAccountName": "system-frontend"},
				"status": map[string]any{
					"conditions":            []any{map[string]any{"type": "Ready", "status": "True"}},
					"initContainerStatuses": []any{map[string]any{"name": "linkerd-proxy", "ready": fixture.name != "unmeshed caller"}},
				},
			})
			pod.SetLabels(map[string]string{"app": "olares-app", "linkerd.io/control-plane-ns": "os-mesh"})
			listKinds := map[schema.GroupVersionResource]string{{Version: "v1", Resource: "pods"}: "PodList"}
			provider := activationClientProvider{fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, &route, &auth, &policy, binding, pod)}
			rendered, err := renderActivationChart(t, space, "alice", true, true, provider, files...)
			if fixture.expectedError != "" {
				if err == nil || !strings.Contains(err.Error(), fixture.expectedError) {
					t.Fatalf("cutover did not require %q: %v", fixture.expectedError, err)
				}
				return
			}
			docs := decodeActivationObjects(t, rendered, err)
			spec := releaseActivationObject(t, docs, system, "Deployment", "system-server")
			labels, _, _ := unstructured.NestedStringMap(spec, "template", "metadata", "labels")
			for _, selected := range []struct {
				name string
				want bool
			}{
				{"systemserver-existing-3000", true},
				{"systemserver-existing-28080", false},
				{"systemserver-existing-9091", false},
			} {
				server := releaseActivationObject(t, docs, system, "Server", selected.name)
				selector := server["podSelector"].(map[string]any)["matchLabels"].(map[string]any)
				match := true
				for key, value := range selector {
					match = match && labels[key] == value
				}
				if match != selected.want {
					t.Fatalf("unexpected policy activation for %s: %t", selected.name, match)
				}
			}
		})
	}
}
