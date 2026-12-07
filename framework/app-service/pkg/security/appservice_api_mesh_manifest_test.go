package security

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	syaml "sigs.k8s.io/yaml"
)

func renderAppServiceMeshManifests(t *testing.T, values map[string]any) (map[string]map[string]any, error) {
	t.Helper()
	return renderMeshManifests(t, values,
		"../../.olares/config/cluster/deploy/appservice_deploy.yaml",
		"../../.olares/config/cluster/deploy/appservice_api_guard.yaml",
		"../../../market/.olares/config/cluster/deploy/market_deploy.yaml",
		"../../../market/.olares/config/cluster/deploy/market_backend_guard.yaml",
	)
}

func renderMeshManifests(t *testing.T, values map[string]any, templates ...string) (map[string]map[string]any, error) {
	t.Helper()
	return renderMeshManifestsInNamespace(t, "os-framework", false, values, templates...)
}

func renderMeshManifestsInNamespace(t *testing.T, namespace string, onlyReleaseNamespace bool, values map[string]any, templates ...string) (map[string]map[string]any, error) {
	t.Helper()
	return renderMeshRelease(t, "mesh-test", namespace, onlyReleaseNamespace, values, templates...)
}

func renderMeshRelease(t *testing.T, release, namespace string, onlyReleaseNamespace bool, values map[string]any, templates ...string) (map[string]map[string]any, error) {
	var inputs []runtime.Object
	if api, ok := values["appServiceAPI"].(map[string]any); ok {
		phase := fm.Prepared
		if api["strict"] == true {
			phase = fm.StrictAPI
		}
		if market, ok := values["marketBackendMTLS"].(map[string]any); ok {
			if market["prepare"] == true {
				phase = fm.PreparedMarket
			}
			if market["activate"] == true {
				phase = fm.StrictMarket
			}
		}
		inputs = append(inputs, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: fm.FrameworkRecord, Namespace: fm.Namespace}, Data: map[string]string{"phase": phase}})
	}
	var cluster engine.ClientProvider
	if len(inputs) > 0 {
		scheme := runtime.NewScheme()
		if err := core.AddToScheme(scheme); err != nil {
			t.Fatal(err)
		}
		cluster = activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, inputs...)}
	}
	return renderMeshWithCluster(t, release, namespace, onlyReleaseNamespace, values, cluster, templates...)
}

const filesControllerPolicies = "@controller/files"
const vaultControllerPolicies = "@controller/vault"

// Exercise the controller compiler and the workload chart at their real ownership boundary.
func projectedReleasePolicy(file, namespace, account string, values map[string]any) ([]unstructured.Unstructured, error) {
	name := strings.TrimSuffix(filepath.Base(file), ".yaml")
	switch name {
	case "access-internal-gateway", "l4-mtls-channel", "infisical_mesh", "integration_mesh", "provider-mesh",
		"activation-mesh", "nonce-mesh", "bfl-api-mtls", "bfl-app-list-mtls", "bfl-tenant-api-mtls", "bfl-vault-rpc-mtls":
		options, _ := values["bfl"].(map[string]any)
		tenant, _ := options["username"].(string)
		input := trafficpolicy.Inputs{Namespace: namespace, Tenant: tenant, AutheliaAccount: account, ProviderCompatibility: true}
		if name == "activation-mesh" {
			legacy, err := os.ReadFile("../../networkpolicy/systemrules/testdata/legacy-activation.json")
			if err != nil {
				return nil, err
			}
			catalog, err := systemrules.Decode(string(legacy))
			if err != nil {
				return nil, err
			}
			for _, route := range catalog.Routes {
				var accounts []map[string]string
				for _, id := range route.Sources {
					s := catalog.Sources[id]
					accounts = append(accounts, map[string]string{"name": s.Account, "namespace": s.SourceNamespace(namespace)})
				}
				input.SystemRoutes = append(input.SystemRoutes, route.MeshRoute(accounts))
			}
		}
		return trafficpolicy.Objects(name, input)
	}
	return nil, nil
}

func projectedYAML(file, namespace, account string, values map[string]any) (string, error) {
	objects, err := projectedReleasePolicy(file, namespace, account, values)
	if err != nil {
		return "", err
	}
	var documents []string
	for i := range objects {
		data, err := syaml.Marshal(objects[i].Object)
		if err != nil {
			return "", err
		}
		documents = append(documents, string(data))
	}
	return strings.Join(documents, "---\n"), nil
}

func renderMeshWithCluster(t *testing.T, release, namespace string, onlyReleaseNamespace bool, values map[string]any, cluster engine.ClientProvider, templates ...string) (map[string]map[string]any, error) {
	t.Helper()
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "app-service-mesh-test"}}
	var projected []unstructured.Unstructured
	for _, file := range templates {
		var objs []unstructured.Unstructured
		var err error
		switch filepath.Base(file) {
		case "appservice_api_guard.yaml", "market_backend_guard.yaml":
			if values["appServiceAPI"] != nil || values["marketBackendMTLS"] != nil {
				state, e := fm.ImportFramework(values["appServiceAPI"], values["marketBackendMTLS"])
				if e != nil {
					return nil, e
				}
				if filepath.Base(file) == "appservice_api_guard.yaml" {
					objs, err = state.AppObjects()
				} else {
					objs, err = state.MarketObjects()
				}
			}
		}
		if file == filesControllerPolicies {
			var scope fm.FilesProfile
			b, e := json.Marshal(values["filesBackendHTTPMesh"])
			if e != nil {
				return nil, e
			}
			if e = json.Unmarshal(b, &scope); e != nil {
				return nil, e
			}
			if namespace != fm.Namespace && scope.Enforce {
				return nil, fmt.Errorf("Files grants require os-framework")
			}
			if namespace == fm.Namespace {
				objs, err = scope.Objects()
			}
		}
		if file == vaultControllerPolicies {
			post, _ := values["vaultRPCPostOnly"].(bool)
			objs, err = fm.VaultObjects(post, nil)
		}
		if err != nil {
			return nil, err
		}
		projected = append(projected, objs...)
		profile, err := projectedReleasePolicy(file, namespace, "os-internal", values)
		if err != nil {
			return nil, err
		}
		for _, o := range profile {
			if !onlyReleaseNamespace || o.GetNamespace() == namespace {
				projected = append(projected, o)
			}
		}
		if file == filesControllerPolicies || file == vaultControllerPolicies {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + filepath.Base(file), Data: data})
		addL4ReleaseFile(t, c, file)
	}
	values["rootPath"] = "/olares"
	input, err := chartutil.ToRenderValues(c, values, chartutil.ReleaseOptions{Name: release, Namespace: namespace}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var files map[string]string
	if cluster == nil {
		files, err = engine.Render(c, input)
	} else {
		files, err = engine.RenderWithClientProvider(c, input, cluster)
	}
	if err != nil {
		return nil, err
	}
	resources := make(map[string]map[string]any)
	for _, contents := range files {
		decoder := yaml.NewDecoder(strings.NewReader(contents))
		for {
			var item map[string]any
			if err := decoder.Decode(&item); err == io.EOF {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			if len(item) == 0 {
				continue
			}
			meta := item["metadata"].(map[string]any)
			if onlyReleaseNamespace && meta["namespace"] != namespace {
				continue
			}
			key := item["kind"].(string) + "/" + meta["name"].(string)
			if _, ok := resources[key]; ok {
				t.Fatalf("duplicate rendered resource: %s", key)
			}
			resources[key] = item
		}
	}
	for _, o := range projected {
		key := o.GetKind() + "/" + o.GetName()
		if resources[key] != nil {
			t.Fatalf("Helm also emitted controller policy %s", key)
		}
		data, err := syaml.Marshal(o.Object)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := yaml.Unmarshal(data, &obj); err != nil {
			t.Fatal(err)
		}
		resources[key] = obj
	}
	addControllerMeshPolicies(t, resources)
	return resources, nil
}

const appServiceCharts = "../../.olares/config/cluster/deploy/"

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

func TestStrictSettingsGatewayAppServiceWrite(t *testing.T) {
	const route = "settings-system-envs-gateway-save"
	const service = "Service/app-service-settings"
	ingress := "NetworkPolicy/" + SettingsGatewayAppServiceIngressName
	render := func(strict bool) map[string]map[string]any {
		t.Helper()
		resources, err := renderAppServiceMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{
			"strict": strict, "tenants": []string{"alice", "bob"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return resources
	}
	prepared := render(false)
	for _, key := range []string{service, ingress, "HTTPRoute/" + route, "MeshTLSAuthentication/" + route, "AuthorizationPolicy/" + route} {
		if prepared[key] != nil {
			t.Fatalf("preparatory app-service exposed Settings write resource %s", key)
		}
	}

	active := render(true)
	checkExactAuthGrant(t, active, route, "app-service-api", "PUT", "/app-service/v1/settings/systemenvs", "app-gateway-proxy", "os-gateway")
	if active[service] == nil {
		t.Fatal("strict app-service did not expose its dedicated Settings Service")
	}
	if spec := active[service]["spec"]; !reflect.DeepEqual(spec, map[string]any{
		"type": "ClusterIP",
		"selector": map[string]any{
			"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
		},
		"ports": []any{map[string]any{
			"name": "http", "appProtocol": "http", "protocol": "TCP", "port": 6755, "targetPort": 6755,
		}},
	}) {
		t.Fatalf("Settings Service exposed the wrong app-service instances or ports: %v", spec)
	}
	if ns := active[service]["metadata"].(map[string]any)["namespace"]; ns != "os-framework" {
		t.Fatalf("Settings Service is in the wrong namespace: %v", ns)
	}
	server := active["Server/app-service-api"]["spec"].(map[string]any)
	if server["accessPolicy"] != "deny" || server["port"] != 6755 {
		t.Fatalf("Settings Service does not target the default-deny listener: %v", server)
	}

	payload, err := json.Marshal(active[ingress])
	if err != nil {
		t.Fatal(err)
	}
	var policy netv1.NetworkPolicy
	if err := json.Unmarshal(payload, &policy); err != nil {
		t.Fatal(err)
	}
	policy.Annotations = map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"}
	if !IsSettingsGatewayAppServiceIngress(&policy) {
		t.Fatalf("rendered Settings ingress differs from the controller contract: %+v", policy.Spec)
	}
	for name, drift := range map[string]func(*netv1.NetworkPolicy){
		"source namespace": func(np *netv1.NetworkPolicy) { np.Spec.Ingress[0].From[0].NamespaceSelector = nil },
		"gateway selector": func(np *netv1.NetworkPolicy) {
			delete(np.Spec.Ingress[0].From[0].PodSelector.MatchLabels, "gateway.envoyproxy.io/owning-gateway-name")
		},
		"Linkerd selector": func(np *netv1.NetworkPolicy) {
			delete(np.Spec.Ingress[0].From[0].PodSelector.MatchLabels, "linkerd.io/control-plane-ns")
		},
		"destination enrollment": func(np *netv1.NetworkPolicy) {
			delete(np.Spec.PodSelector.MatchLabels, "traffic.olares.io/app-service-api-mtls")
		},
		"additional listener": func(np *netv1.NetworkPolicy) {
			np.Spec.Ingress[0].Ports = append(np.Spec.Ingress[0].Ports, tcpPort(6755))
		},
		"Helm owner": func(np *netv1.NetworkPolicy) {
			delete(np.Annotations, "meta.helm.sh/release-name")
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := policy.DeepCopy()
			drift(changed)
			if IsSettingsGatewayAppServiceIngress(changed) {
				t.Fatal("controller accepted a changed Settings ingress grant")
			}
		})
	}
}

func TestAppServiceAPIIngressScopesTenantSystemServers(t *testing.T) {
	resources, err := renderAppServiceMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{
		"strict": true, "tenants": []string{"alice", "bob"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(resources["NetworkPolicy/"+SystemServerAppServiceIngressName])
	if err != nil {
		t.Fatal(err)
	}
	var policy netv1.NetworkPolicy
	if err := json.Unmarshal(payload, &policy); err != nil {
		t.Fatal(err)
	}
	policy.Annotations = map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"}
	selector := map[string]string{"app": "systemserver", platformMeshControlPlaneLabel: "os-mesh"}
	want := []netv1.NetworkPolicyIngressRule{{
		From:  []netv1.NetworkPolicyPeer{platformPeer("user-system-alice", selector), platformPeer("user-system-bob", selector)},
		Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
	}}
	if !IsSystemServerAppServiceIngress(&policy) || !reflect.DeepEqual(policy.Spec.Ingress, want) {
		t.Fatalf("unexpected App Service ingress for tenant system-servers: %+v", policy.Spec)
	}
	if !HasSystemServerAppServiceIngressForTenant(&policy, "alice", "namespace-alice") ||
		!HasSystemServerAppServiceIngressForTenant(&policy, "bob", "namespace-bob") ||
		HasSystemServerAppServiceIngressForTenant(&policy, "carol", "namespace-carol") {
		t.Fatal("legacy Helm grant must satisfy only its listed tenant peers")
	}
	for name, drift := range map[string]func(*netv1.NetworkPolicy){
		"source namespace": func(np *netv1.NetworkPolicy) {
			np.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] = "os-framework"
		},
		"source pod selector": func(np *netv1.NetworkPolicy) { np.Spec.Ingress[0].From[0].PodSelector = nil },
		"direct HTTP port": func(np *netv1.NetworkPolicy) {
			np.Spec.Ingress[0].Ports = append(np.Spec.Ingress[0].Ports, tcpPort(6755))
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := policy.DeepCopy()
			drift(changed)
			if IsSystemServerAppServiceIngress(changed) {
				t.Fatal("controller accepted a changed tenant ingress grant")
			}
		})
	}
}

func TestAppServiceAPIMeshRolloutAndPortBoundaries(t *testing.T) {
	meshValues := func(strict bool) map[string]any {
		return map[string]any{"appServiceAPI": map[string]any{
			"strict": strict, "tenants": []string{"alice", "bob"},
		}}
	}
	podMetadata := func(docs map[string]map[string]any, key string) map[string]any {
		t.Helper()
		return docs[key]["spec"].(map[string]any)["template"].(map[string]any)["metadata"].(map[string]any)
	}

	baseline, err := renderAppServiceMeshManifests(t, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if baseline["Server/app-service-api"] != nil {
		t.Fatal("API policies require installer-supplied tenant inventory")
	}
	if _, err := renderAppServiceMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{"strict": true}}); err == nil {
		t.Fatal("activated API workload without prepared policies")
	}
	preparing := meshValues(false)
	prepared, err := renderAppServiceMeshManifests(t, preparing)
	if err != nil {
		t.Fatal(err)
	}
	const app = "StatefulSet/app-service"
	const market = "Deployment/market-deployment"
	if prepared["Server/app-service-api"] == nil {
		t.Fatal("installer inventory must prepare the API policies")
	}
	metadataBefore := podMetadata(prepared, app)
	annotationsBefore := metadataBefore["annotations"].(map[string]any)
	if annotationsBefore["linkerd.io/inject"] != "enabled" || annotationsBefore["config.linkerd.io/proxy-enable-native-sidecar"] != "true" || annotationsBefore["config.linkerd.io/skip-inbound-ports"] != "8433,8444" || metadataBefore["labels"].(map[string]any)["traffic.olares.io/app-service-api-mtls"] != nil {
		t.Fatal("fresh installation must inject the proxy before enrolling port 6755")
	}
	if !reflect.DeepEqual(podMetadata(prepared, app), podMetadata(baseline, app)) {
		t.Fatal("policy preparation changes the receiving workload")
	}
	if a := podMetadata(prepared, market)["annotations"].(map[string]any); a["linkerd.io/inject"] != "enabled" ||
		a["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
		t.Fatal("Market needs its proxy before its existing init checks")
	}

	activeValues := meshValues(true)
	withoutMarketStrict, err := renderAppServiceMeshManifests(t, activeValues)
	if err != nil {
		t.Fatal(err)
	}
	if withoutMarketStrict["HTTPRoute/market-lifecycle-alice"] != nil ||
		withoutMarketStrict["AuthorizationPolicy/market-cluster-apps"] != nil ||
		withoutMarketStrict["AuthorizationPolicy/market-status-user"] == nil {
		t.Fatal("Market without strict ingress may use the existing status aggregation routes only")
	}
	marketPod := podMetadata(withoutMarketStrict, market)
	if a := marketPod["annotations"].(map[string]any); a["linkerd.io/inject"] != "enabled" ||
		a["config.linkerd.io/proxy-enable-native-sidecar"] != "true" || a["traffic.olares.io/app-service-api-client"] != "required" {
		t.Fatal("the strict app-service API must enroll the Market caller without a separate value")
	}
	marketSpec := withoutMarketStrict[market]["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	init := marketSpec["initContainers"].([]any)
	if len(init) != 1 || !strings.Contains(init[0].(map[string]any)["command"].([]any)[2].(string), "/app-service/v1/terminus/version") {
		t.Fatal("Market must verify the authorized version endpoint through its proxy")
	}
	bootstrap := withoutMarketStrict["NetworkPolicy/"+MarketAppServiceIngressName]
	policyJSON, err := json.Marshal(bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	var policy netv1.NetworkPolicy
	if err := json.Unmarshal(policyJSON, &policy); err != nil {
		t.Fatal(err)
	}
	policy.Annotations = map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"}
	if !IsMarketAppServiceIngress(&policy) {
		t.Fatal("rendered Market bootstrap differs from the controller contract")
	}
	policy.Spec.Ingress[0].From = nil
	if IsMarketAppServiceIngress(&policy) {
		t.Fatal("controller accepted a Market bootstrap with unrestricted callers")
	}
	for _, name := range []string{"settings-user-create-alice", "settings-user-create-status-alice", "settings-user-delete-alice"} {
		if withoutMarketStrict["HTTPRoute/"+name] != nil {
			t.Fatalf("user provisioning must be opt-in: %s", name)
		}
	}
	activeValues["appServiceAPI"].(map[string]any)["userProvisioners"] = []string{"alice"}
	activeValues["marketBackendMTLS"] = map[string]any{"prepare": true, "activate": true, "tenants": []string{"alice", "bob"}}
	rollout, err := renderAppServiceMeshManifests(t, activeValues)
	if err != nil {
		t.Fatal(err)
	}
	if rollout["Server/market-backend"] == nil || rollout["Server/market-chart-repository"] == nil {
		t.Fatal("Market rollout needs strict ingress for both API and Chart")
	}
	for _, tenant := range []string{"alice", "bob"} {
		name := "market-lifecycle-" + tenant
		if rollout["HTTPRoute/"+name] != nil || rollout["AuthorizationPolicy/"+name] != nil {
			t.Fatalf("Market rollout must not grant lifecycle access: %s", name)
		}
	}
	mesh := activeValues["appServiceAPI"].(map[string]any)
	mesh["marketLifecycleTenants"] = []string{"alice", "bob"}
	activeValues["marketBackendMTLS"] = map[string]any{"prepare": true, "activate": false, "tenants": []string{"alice", "bob"}}
	if _, err := renderAppServiceMeshManifests(t, activeValues); err == nil {
		t.Fatal("Market lifecycle routes accepted unactivated Market ingress")
	}
	activeValues["marketBackendMTLS"] = map[string]any{"prepare": true, "activate": true, "tenants": []string{"alice"}}
	if _, err := renderAppServiceMeshManifests(t, activeValues); err == nil {
		t.Fatal("Market lifecycle routes accepted different ingress and API tenant inventories")
	}
	mesh["marketLifecycleTenants"] = []string{"alice"}
	scoped, err := renderAppServiceMeshManifests(t, activeValues)
	if err != nil {
		t.Fatal(err)
	}
	if scoped["AuthorizationPolicy/market-lifecycle-alice"] == nil ||
		scoped["AuthorizationPolicy/market-lifecycle-bob"] != nil {
		t.Fatal("discovery of a read-only tenant changed the explicit Market write cohort")
	}
	mesh["marketLifecycleTenants"] = []string{"alice", "bob"}
	activeValues["marketBackendMTLS"] = map[string]any{"prepare": true, "activate": true, "tenants": []string{"bob", "alice"}}
	active, err := renderAppServiceMeshManifests(t, activeValues)
	if err != nil {
		t.Fatal(err)
	}
	metadata := podMetadata(active, app)
	annotations := metadata["annotations"].(map[string]any)
	if annotations["linkerd.io/inject"] != "enabled" ||
		annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" ||
		annotations["config.linkerd.io/default-inbound-policy"] != "deny" ||
		annotations["config.linkerd.io/skip-inbound-ports"] != "8433,8444" || annotations["config.linkerd.io/skip-outbound-ports"] != nil {
		t.Fatalf("unexpected port posture: %v", annotations)
	}
	if !reflect.DeepEqual(active["Service/app-service"]["spec"], baseline["Service/app-service"]["spec"]) {
		t.Fatal("activation changes the Webhook or JWKS Service")
	}
	server := active["Server/app-service-api"]["spec"].(map[string]any)
	wantSelector := map[string]any{"matchLabels": map[string]any{
		"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
	}}
	if server["accessPolicy"] != "deny" || server["port"] != 6755 ||
		!reflect.DeepEqual(server["podSelector"], wantSelector) ||
		metadata["labels"].(map[string]any)["traffic.olares.io/app-service-api-mtls"] != "required" {
		t.Fatalf("unexpected API server boundary: %v", server)
	}
	if active["ValidatingAdmissionPolicy/olares-app-service-api-mtls-pods"]["spec"].(map[string]any)["failurePolicy"] != "Fail" {
		t.Fatal("enrolled Pods must fail closed")
	}
	for _, name := range []string{"settings-user-create-bob", "settings-user-create-status-bob", "settings-user-delete-bob"} {
		if active["HTTPRoute/"+name] != nil || active["AuthorizationPolicy/"+name] != nil {
			t.Fatalf("ordinary tenant received provisioning access: %s", name)
		}
	}
	for _, tc := range []struct{ name, namespace, account, method, path, userHeader, pathType string }{
		{"user-apps-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "/app-service/v1/user-apps/alice", "", "Exact"},
		{"user-apps-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "/app-service/v1/user-apps/bob", "", "Exact"},
		{"users-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "/app-service/v1/users", "alice", "Exact"},
		{"users-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "/app-service/v1/users", "bob", "Exact"},
		{"market-image-info", "os-framework", "market-sa", "POST", "/app-service/v1/apps/image-info", "", "Exact"},
		{"market-status-user", "os-framework", "market-sa", "GET", "/app-service/v1/user-info", "", "Exact"},
		{"market-status-user-resource", "os-framework", "market-sa", "GET", "/app-service/v1/user/resource", "", "Exact"},
		{"market-status-cluster-resource", "os-framework", "market-sa", "GET", "/app-service/v1/cluster/resource", "", "Exact"},
		{"market-cluster-apps", "os-framework", "market-sa", "GET", "/app-service/v1/all/apps", "", "Exact"},
		{"market-status-version", "os-framework", "market-sa", "GET", "/app-service/v1/terminus/version", "", "Exact"},
		{"settings-apps-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "/app-service/v1/apps", "alice", "Exact"},
		{"settings-compute-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "/app-service/v1/compute-resources", "alice", "Exact"},
		{"settings-system-envs-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "/app-service/v1/systemenvs", "alice", "Exact"},
		{"settings-user-envs-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "/app-service/v1/userenvs", "alice", "Exact"},
		{"settings-system-envs-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "/app-service/v1/systemenvs", "bob", "Exact"},
		{"settings-user-envs-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "/app-service/v1/userenvs", "bob", "Exact"},
		{"settings-user-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "/app-service/v1/users/bob", "bob", "Exact"},
		{"settings-app-env-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "^/app-service/v1/apps/[a-z0-9]([a-z0-9-]*[a-z0-9])?/env$", "alice", "RegularExpression"},
		{"settings-app-env-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "^/app-service/v1/apps/[a-z0-9]([a-z0-9-]*[a-z0-9])?/env$", "bob", "RegularExpression"},
		{"control-hub-apps-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "/app-service/v1/control-hub/apps", "alice", "Exact"},
		{"control-hub-apps-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "/app-service/v1/control-hub/apps", "bob", "Exact"},
		{"settings-user-delete-alice", "user-system-alice", "bytetrade-sys-ops", "DELETE", "^/app-service/v1/users/[a-z0-9]([a-z0-9-]*[a-z0-9])?$", "alice", "RegularExpression"},
		{"settings-user-create-alice", "user-system-alice", "bytetrade-sys-ops", "POST", "/app-service/v1/users", "alice", "Exact"},
		{"settings-user-create-status-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "^/app-service/v1/users/[a-z0-9]([a-z0-9-]*[a-z0-9])?/status$", "alice", "RegularExpression"},
		{"settings-app-entrance-reads-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "^/app-service/v1/applications/[a-z0-9]([a-z0-9-]*[a-z0-9])?/(entrances|setup)$", "alice", "RegularExpression"},
		{"settings-app-entrance-reads-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "^/app-service/v1/applications/[a-z0-9]([a-z0-9-]*[a-z0-9])?/(entrances|setup)$", "bob", "RegularExpression"},
		{"settings-app-permissions-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "^/app-service/v1/perms/[a-z0-9]([a-z0-9-]*[a-z0-9])?$", "alice", "RegularExpression"},
		{"settings-app-permissions-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "^/app-service/v1/perms/[a-z0-9]([a-z0-9-]*[a-z0-9])?$", "bob", "RegularExpression"},
		{"settings-app-providers-alice", "user-system-alice", "bytetrade-sys-ops", "GET", "^/app-service/v1/apps/provider-registry/[a-z0-9]([a-z0-9-]*[a-z0-9])?$", "alice", "RegularExpression"},
		{"settings-app-providers-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "^/app-service/v1/apps/provider-registry/[a-z0-9]([a-z0-9-]*[a-z0-9])?$", "bob", "RegularExpression"},
		{"settings-attachments-bob", "user-system-bob", "bytetrade-sys-ops", "GET", "^/app-service/v1/applications/[a-z0-9][a-z0-9-]*/(attachments|attachment-capabilities|device-inventory)$", "bob", "RegularExpression"},
	} {
		route := active["HTTPRoute/"+tc.name]["spec"].(map[string]any)
		match := map[string]any{
			"path": map[string]any{"type": tc.pathType, "value": tc.path}, "method": tc.method,
		}
		if strings.HasPrefix(tc.name, "settings-attachments-") {
			pattern := regexp.MustCompile(tc.path)
			for _, path := range []string{"/app-service/v1/applications/olares-app/attachments", "/app-service/v1/applications/app-3/device-inventory", "/app-service/v1/applications/a/attachment-capabilities"} {
				if !pattern.MatchString(path) {
					t.Fatalf("Settings route misses supported path %s", path)
				}
			}
			for _, path := range []string{"/app-service/v1/applications/a/setup", "/app-service/v1/applications/a/attachments/extra", "/app-service/v1/applications/a/../a/attachments", "/app-service/v1/applications/a%2fb/attachments", "/app-service/v1/applications/a/attachments/", "/v1/applications/a/attachments"} {
				if pattern.MatchString(path) {
					t.Fatalf("Settings route admits unrelated path %s", path)
				}
			}
		}
		if strings.HasPrefix(tc.name, "settings-app-entrance-reads-") {
			pattern := regexp.MustCompile(tc.path)
			for _, path := range []string{"/app-service/v1/applications/olares-app/entrances", "/app-service/v1/applications/a/setup"} {
				if !pattern.MatchString(path) {
					t.Fatalf("entrance policy misses %s", path)
				}
			}
			for _, path := range []string{"/app-service/v1/applications/a/files/setup", "/app-service/v1/applications/a%2fb/setup", "/app-service/v1/applications/a/policy", "/app-service/v1/applications/a/setup/extra"} {
				if pattern.MatchString(path) {
					t.Fatalf("entrance policy admits %s", path)
				}
			}
		}
		if strings.HasPrefix(tc.name, "settings-app-permissions-") || strings.HasPrefix(tc.name, "settings-app-providers-") {
			prefix := "/app-service/v1/perms/"
			if strings.HasPrefix(tc.name, "settings-app-providers-") {
				prefix = "/app-service/v1/apps/provider-registry/"
			}
			pattern := regexp.MustCompile(tc.path)
			for _, app := range []string{"a", "olares-app", "app-3"} {
				if !pattern.MatchString(prefix + app) {
					t.Fatalf("Settings route %s misses app %s", tc.name, app)
				}
			}
			for _, suffix := range []string{"", "a/", "a-/b", "a%2fb", "../a", "provider-registry/type/group/version"} {
				if pattern.MatchString(prefix + suffix) {
					t.Fatalf("Settings route %s admits unrelated path %s", tc.name, prefix+suffix)
				}
			}
		}
		if tc.userHeader != "" {
			match["headers"] = []any{map[string]any{"name": "X-Bfl-User", "type": "Exact", "value": tc.userHeader}}
		}
		wantRules := []any{map[string]any{"matches": []any{match}}}
		wantParents := []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "app-service-api"}}
		if !reflect.DeepEqual(route["rules"], wantRules) || !reflect.DeepEqual(route["parentRefs"], wantParents) {
			t.Fatalf("incorrect request scope for %s: %v", tc.name, route)
		}
		wantIdentity := []any{map[string]any{"kind": "ServiceAccount", "namespace": tc.namespace, "name": tc.account}}
		if !reflect.DeepEqual(active["MeshTLSAuthentication/"+tc.name]["spec"].(map[string]any)["identityRefs"], wantIdentity) {
			t.Fatalf("incorrect tenant or identity for %s", tc.name)
		}
		authz := active["AuthorizationPolicy/"+tc.name]["spec"].(map[string]any)
		if !reflect.DeepEqual(authz["targetRef"], map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": tc.name}) ||
			!reflect.DeepEqual(authz["requiredAuthenticationRefs"], []any{map[string]any{
				"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": tc.name,
			}}) {
			t.Fatalf("incorrect authorization references for %s: %v", tc.name, authz)
		}
	}
}

func TestAppServiceMeshRequiresExplicitValidTenants(t *testing.T) {
	for _, tenants := range [][]string{nil, {"other/tenant"}, {"tenant", "tenant"}} {
		_, err := renderAppServiceMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{
			"tenants": tenants,
		}})
		if err == nil {
			t.Fatalf("accepted invalid tenant inventory %v", tenants)
		}
	}
	for _, provisioners := range [][]string{{"outside"}, {"alice", "alice"}} {
		_, err := renderAppServiceMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{
			"tenants": []string{"alice", "bob"}, "userProvisioners": provisioners,
		}})
		if err == nil {
			t.Fatalf("accepted invalid user provisioners %v", provisioners)
		}
	}
}

func TestSystemAppFrontendsRequireEntryMeshOnFreshInstall(t *testing.T) {
	const chart = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/"
	const namespace = "user-space-alice"
	values := map[string]any{
		"bfl":       map[string]any{"username": "alice"},
		"userspace": map[string]any{"appCache": "/cache", "appData": "/app", "userData": "/user"},
	}
	resources, err := renderMeshManifestsInNamespace(t, namespace, true, values, chart+"olares-app.yaml", chart+"traffic-policy-enrollment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	enrollment := resources["RoleBinding/olares-mesh-system-apps-alice"]
	profile := enrollment["metadata"].(map[string]any)["labels"].(map[string]any)["traffic.olares.io/release-mesh"].(string)
	for _, name := range trafficpolicy.Templates(profile, namespace, namespace) {
		objects, err := trafficpolicy.Objects(name, trafficpolicy.Inputs{Namespace: namespace, Tenant: "alice"})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range objects {
			if o.GetNamespace() != namespace {
				t.Fatalf("frontend policy targets another tenant: %s", o.GetNamespace())
			}
			resources[o.GetKind()+"/"+o.GetName()] = o.Object
		}
	}
	for _, frontend := range []struct {
		name, service string
		targetPort    int
	}{
		{"control-hub", "control-hub-service", 82},
		{"files", "files-fe-service", 88},
		{"vault", "vault-service", 89},
		{"market", "appstore-fe-service", 90},
	} {
		t.Run(frontend.name, func(t *testing.T) {
			serverName := frontend.name + "-frontend"
			grantName := serverName + "-entry"
			for _, key := range []string{"Service/" + frontend.service, "Server/" + serverName, "MeshTLSAuthentication/" + grantName, "AuthorizationPolicy/" + grantName} {
				if resources[key] == nil {
					t.Fatalf("fresh install did not render %s in %s", key, namespace)
				}
			}
			service := resources["Service/"+frontend.service]["spec"].(map[string]any)
			port := service["ports"].([]any)[0].(map[string]any)
			server := resources["Server/"+serverName]["spec"].(map[string]any)
			if port["port"] != 80 || port["targetPort"] != frontend.targetPort || server["port"] != int64(frontend.targetPort) ||
				server["accessPolicy"] != "deny" || server["proxyProtocol"] != "HTTP/1" ||
				!reflect.DeepEqual(server["podSelector"], map[string]any{"matchLabels": service["selector"]}) {
				t.Fatalf("Linkerd policy does not protect the service target: %v / %v", service, server)
			}
			authn := resources["MeshTLSAuthentication/"+grantName]["spec"].(map[string]any)
			authz := resources["AuthorizationPolicy/"+grantName]["spec"].(map[string]any)
			if !reflect.DeepEqual(authn, map[string]any{"identityRefs": []any{map[string]any{
				"kind": "ServiceAccount", "namespace": "os-gateway", "name": "app-gateway-proxy",
			}}}) || !reflect.DeepEqual(authz, map[string]any{
				"targetRef":                  map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": serverName},
				"requiredAuthenticationRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": grantName}},
			}) {
				t.Fatalf("wrong Entry gateway authorization: %v / %v", authn, authz)
			}
		})
	}
}

func TestFilesBackendHTTPMeshRequiresRegisteredMethodPathAndCaller(t *testing.T) {
	const chart = filesControllerPolicies
	const deploy = "../../../files/.olares/config/cluster/deploy/files_deploy.yaml"
	caller := map[string]any{"namespace": "user-system-alice", "name": "bytetrade-sys-ops"}
	grant := map[string]any{"method": "GET", "path": "/api/resources", "callers": []any{caller}}
	render := func(ns string, enforce bool, grants ...map[string]any) (map[string]map[string]any, error) {
		return renderMeshManifestsInNamespace(t, ns, false, map[string]any{
			"filesBackendHTTPMesh": map[string]any{"enforce": enforce, "grants": grants},
		}, chart)
	}
	defaults, err := renderMeshManifests(t, map[string]any{"fs_type": "local"}, chart, deploy)
	if err != nil {
		t.Fatal(err)
	}
	service := defaults["Service/files-service"]["spec"].(map[string]any)
	port := service["ports"].([]any)[0].(map[string]any)
	server := defaults["Server/files-backend-http"]["spec"].(map[string]any)
	if port["port"] != 80 || port["targetPort"] != 80 || port["appProtocol"] != "http" ||
		server["port"] != port["targetPort"] || server["proxyProtocol"] != "HTTP/1" ||
		server["accessPolicy"] != "cluster-authenticated" ||
		!reflect.DeepEqual(server["podSelector"], map[string]any{"matchLabels": service["selector"]}) {
		t.Fatalf("Files HTTP Service and mTLS Server do not agree: %v / %v", service, server)
	}
	samba := defaults["Service/files-samba"]["spec"].(map[string]any)
	sambaPort := samba["ports"].([]any)[0].(map[string]any)
	if samba["type"] != "NodePort" || sambaPort["port"] != 445 || sambaPort["targetPort"] != 445 {
		t.Fatalf("mesh Server must leave the SMB listener unchanged: %v", samba)
	}
	docs, err := render("os-framework", true, grant)
	if err != nil {
		t.Fatal(err)
	}
	spec := docs["Server/files-backend-http"]["spec"].(map[string]any)
	if spec["port"] != 80 || spec["accessPolicy"] != "deny" {
		t.Fatalf("Files strict Server changed scope: %v", spec)
	}
	name := profileRuleName("files-http-", "GET Exact /api/resources")
	checkExactAuthGrant(t, docs, name, "files-backend-http", "GET", "/api/resources", "bytetrade-sys-ops", "user-system-alice")
	closed, err := render("os-framework", true)
	if err != nil || len(closed) != 1 || closed["Server/files-backend-http"] == nil {
		t.Fatalf("empty strict Files configuration must have no grants: %v, %v", closed, err)
	}
	for _, invalid := range []map[string]any{
		{"method": "GET", "path": "/", "pathType": "PathPrefix", "callers": []any{caller}},
		{"path": "/api/resources", "callers": []any{caller}},
		{"method": "GET", "path": "/api/*", "callers": []any{caller}},
		{"method": "GET", "path": "/api/resources", "callers": []any{map[string]any{"namespace": "*", "name": "bytetrade-sys-ops"}}},
		{"method": "GET", "path": "/api/resources", "callers": []any{caller, caller}},
	} {
		if _, err := render("os-framework", true, invalid); err == nil {
			t.Fatalf("invalid Files grant was accepted: %v", invalid)
		}
	}
	for _, tc := range []struct {
		ns      string
		enforce bool
		grants  []map[string]any
	}{{"os-framework", false, []map[string]any{grant}}, {"user-space-alice", true, []map[string]any{grant}},
		{"os-framework", true, []map[string]any{grant, grant}}} {
		if _, err := render(tc.ns, tc.enforce, tc.grants...); err == nil {
			t.Fatal("accepted disabled, cross-namespace or duplicate strict Files grant")
		}
	}
}

func TestMarketMeshRequiresEnrollmentAndMatchingTenant(t *testing.T) {
	values := func(prepare, activate bool, tenants ...string) map[string]any {
		return map[string]any{
			"marketBackendMTLS": map[string]any{
				"prepare": prepare, "activate": activate, "tenants": tenants,
			},
			"appServiceAPI": map[string]any{"strict": true, "tenants": []string{"alice", "bob"}},
			"bfl":           map[string]any{"username": "alice"},
		}
	}
	missingReader := values(true, true, "alice")
	delete(missingReader, "appServiceAPI")
	for _, input := range []map[string]any{
		missingReader,
		values(false, true, "alice"),
		values(true, false, "alice", "alice"),
		values(true, false, "*"),
	} {
		if _, err := renderAppServiceMeshManifests(t, input); err == nil {
			t.Fatalf("accepted incomplete or unsafe config %v", input)
		}
	}
	dynamic, err := renderAppServiceMeshManifests(t, values(true, true))
	if err != nil {
		t.Fatal(err)
	}
	if dynamic["Server/market-backend"] == nil || dynamic["NetworkPolicy/market-backend-mtls-ingress"] == nil ||
		dynamic["HTTPRoute/market-provider-alice"] != nil || dynamic["AuthorizationPolicy/market-chart-read"] == nil {
		t.Fatal("controller-only enrollment must preserve the strict listener and Chart reader")
	}

	var marketImage any
	for _, activate := range []bool{false, true} {
		resources, err := renderAppServiceMeshManifests(t, values(true, activate, "alice", "bob"))
		if err != nil {
			t.Fatal(err)
		}
		const enrollment = "traffic.olares.io/market-backend-mtls"
		server := resources["Server/market-backend"]["spec"].(map[string]any)
		if server["port"] != 8080 || server["accessPolicy"] != "deny" ||
			!reflect.DeepEqual(server["podSelector"], map[string]any{"matchLabels": map[string]any{"app": "appstore", enrollment: "required"}}) {
			t.Fatalf("wrong backend policy: %v", server)
		}
		template := resources["Deployment/market-deployment"]["spec"].(map[string]any)["template"].(map[string]any)
		pod := template["metadata"].(map[string]any)
		containers := template["spec"].(map[string]any)["containers"].([]any)
		for _, entry := range containers {
			container := entry.(map[string]any)
			if container["name"] == "appstore-backend" {
				wantPorts := []any{map[string]any{"containerPort": 8080}}
				if activate {
					wantPorts = append(wantPorts, map[string]any{"containerPort": 82})
				}
				if !reflect.DeepEqual(container["ports"], wantPorts) {
					t.Fatalf("Market listeners must be declared for Linkerd Server selection: %v", container["ports"])
				}
				if !activate {
					marketImage = container["image"]
				}
				if marketImage == nil || container["image"] != marketImage {
					t.Fatalf("Market mesh changed the backend image: %v", container["image"])
				}
			}
		}
		if marketImage == nil {
			t.Fatal("Market backend image is missing")
		}
		if (pod["labels"].(map[string]any)[enrollment] == "required") != activate ||
			(pod["annotations"].(map[string]any)["config.linkerd.io/default-inbound-policy"] == "deny") != activate {
			t.Fatalf("incorrect workload activation: %v", pod)
		}
		desktop := resources["Service/market-desktop"]["spec"].(map[string]any)
		wantDesktopSelector := map[string]any{"app": "appstore", enrollment: "required", "linkerd.io/control-plane-ns": "os-mesh"}
		wantDesktopPorts := []any{map[string]any{"name": "http", "port": 81, "targetPort": 8080, "protocol": "TCP"}}
		if !reflect.DeepEqual(desktop["selector"], wantDesktopSelector) || !reflect.DeepEqual(desktop["ports"], wantDesktopPorts) {
			t.Fatalf("desktop Service can select a receiver outside strict Market: %v", desktop)
		}
		ports := resources["Service/appstore-svc"]["spec"].(map[string]any)["ports"].([]any)
		wantPorts := []any{map[string]any{"name": "appstore-backend", "protocol": "TCP", "port": 81, "targetPort": 8080}}
		if !activate {
			wantPorts = append(wantPorts, map[string]any{"name": "appstore-websocket", "protocol": "TCP", "port": 40010, "targetPort": 40010})
		}
		if !reflect.DeepEqual(ports, wantPorts) {
			t.Fatalf("unexpected Service port exposure: %v", ports)
		}
		if resources["ValidatingAdmissionPolicyBinding/olares-market-backend-mtls-pods"] == nil {
			t.Fatal("missing Market pod admission binding")
		}
		for _, tenant := range []string{"alice", "bob"} {
			name := "market-provider-" + tenant
			route := resources["HTTPRoute/"+name]["spec"].(map[string]any)
			wantMatch := map[string]any{
				"path":    map[string]any{"type": "PathPrefix", "value": "/app-store/api/v2"},
				"headers": []any{map[string]any{"name": "X-Bfl-User", "type": "Exact", "value": tenant}},
			}
			if !reflect.DeepEqual(route["rules"], []any{map[string]any{"matches": []any{wantMatch}}}) ||
				!reflect.DeepEqual(route["parentRefs"], []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "market-backend"}}) {
				t.Fatalf("tenant route is broader than its contract: %v", route)
			}
			authn := resources["MeshTLSAuthentication/"+name]["spec"].(map[string]any)
			wantIdentity := map[string]any{"kind": "ServiceAccount", "name": "bytetrade-sys-ops", "namespace": "user-system-" + tenant}
			if !reflect.DeepEqual(authn, map[string]any{"identityRefs": []any{wantIdentity}}) {
				t.Fatalf("incorrect tenant identity: %v", authn)
			}
			authz := resources["AuthorizationPolicy/"+name]["spec"].(map[string]any)
			wantPolicy := map[string]any{
				"targetRef":                  map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name},
				"requiredAuthenticationRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name}},
			}
			if !reflect.DeepEqual(authz, wantPolicy) {
				t.Fatalf("incorrect authorization policy: %v", authz)
			}

			directoryName := "market-model-directory-" + tenant
			directory := resources["HTTPRoute/"+directoryName]["spec"].(map[string]any)
			var directoryMatches []any
			for _, path := range []string{"/app-store/api/v2/llm-providers", "/app-store/api/v2/installed-apps"} {
				directoryMatches = append(directoryMatches, appServiceTenantMatch(tenant, "GET", "Exact", path))
			}
			if !reflect.DeepEqual(directory["parentRefs"], route["parentRefs"]) ||
				!reflect.DeepEqual(directory["rules"], []any{map[string]any{"matches": directoryMatches}}) {
				t.Fatalf("wrong model directory scope: %v", directory)
			}
			directoryAuthn := resources["MeshTLSAuthentication/"+directoryName]["spec"].(map[string]any)
			provider := map[string]any{"kind": "ServiceAccount", "name": "provider-sa", "namespace": "os-framework"}
			if !reflect.DeepEqual(directoryAuthn, map[string]any{"identityRefs": []any{provider, wantIdentity}}) {
				t.Fatalf("wrong model directory identities: %v", directoryAuthn)
			}
			directoryAuthz := resources["AuthorizationPolicy/"+directoryName]["spec"].(map[string]any)
			if !reflect.DeepEqual(directoryAuthz, map[string]any{
				"targetRef":                  map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": directoryName},
				"requiredAuthenticationRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": directoryName}},
			}) {
				t.Fatalf("wrong model directory authorization: %v", directoryAuthz)
			}
		}
	}
}

func addControllerMeshPolicies(t *testing.T, docs map[string]map[string]any) {
	t.Helper()
	var objects []unstructured.Unstructured
	namespaces := map[string]bool{}
	for _, doc := range docs {
		o := unstructured.Unstructured{Object: doc}
		if o.GetKind() == "NetworkPolicy" {
			t.Fatal("Helm chart still writes NetworkPolicy", o.GetName())
		}
		namespaces[o.GetNamespace()] = true
		objects = append(objects, o)
	}
	for ns := range namespaces {
		for _, p := range catalog.MeshPolicies(ns, objects) {
			data, err := syaml.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := yaml.Unmarshal(data, &doc); err != nil {
				t.Fatal(err)
			}
			docs["NetworkPolicy/"+p.Name] = doc
		}
	}
}
