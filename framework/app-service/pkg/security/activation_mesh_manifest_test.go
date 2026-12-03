package security

import (
	"encoding/json"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"k8s.io/utils/ptr"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestTenantActivationMesh(t *testing.T) {
	const systemserver = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/"
	const launcher = "../../../bfl/.olares/config/launcher/templates/"
	const vault = vaultControllerPolicies

	for _, tenant := range []string{"alice", "bob"} {
		t.Run(tenant, func(t *testing.T) {
			space, system := "user-space-"+tenant, "user-system-"+tenant
			values := map[string]any{"bfl": map[string]any{"username": tenant, "prepareAPIMesh": true}}
			docs, err := renderMeshManifestsInNamespace(t, space, false, values,
				systemserver+"activation-mesh.yaml", systemserver+"nonce-mesh.yaml",
				launcher+"bfl-vault-rpc-mtls.yaml", vault)
			if err != nil {
				t.Fatal(err)
			}
			spec := func(kind, name, ns string) map[string]any {
				t.Helper()
				doc := docs[kind+"/"+name]
				if doc == nil || doc["metadata"].(map[string]any)["namespace"] != ns {
					t.Fatalf("missing %s %s/%s", kind, ns, name)
				}
				return doc["spec"].(map[string]any)
			}
			for _, port := range []int{28080, 9091, 3000} {
				server := spec("Server", "systemserver-existing-"+strconv.Itoa(port), system)
				if server["accessPolicy"] != "deny" || server["port"] != port {
					t.Fatalf("listener %d is not default deny: %v", port, server)
				}
			}
			if got := spec("Server", "vault-public-rpc", "os-framework"); got["port"] != 3000 || got["accessPolicy"] != "deny" {
				t.Fatalf("Vault public RPC listener was broadened: %v", got)
			}
			identity := func(name, ns string) map[string]any {
				return map[string]any{"kind": "ServiceAccount", "name": name, "namespace": ns}
			}
			for _, rule := range []struct {
				name, ns, route, parent string
				identities              []any
			}{
				{"activation-password", system, "activation-password", "systemserver-existing-28080", []any{identity("bytetrade-controller", space)}},
				{"activation-login", system, "activation-login", "systemserver-existing-9091", []any{
					identity("app-gateway-proxy", "os-gateway"),
					identity("bfl-login", space), identity("system-frontend", space), identity("bfl-wizard", space),
				}},
				{"activation-vault", system, "activation-vault", "systemserver-existing-3000", []any{
					identity("bfl-wizard", space), identity("system-frontend", space),
				}},
				{"vault-rpc-" + tenant, "os-framework", "vault-public-rpc", "vault-public-rpc", []any{identity("bytetrade-sys-ops", system)}},
			} {
				if refs := spec("MeshTLSAuthentication", rule.name, rule.ns)["identityRefs"]; !reflect.DeepEqual(refs, rule.identities) {
					t.Fatalf("%s granted another identity: %v", rule.name, refs)
				}
				target := map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": rule.route}
				authz := spec("AuthorizationPolicy", rule.name, rule.ns)
				if !reflect.DeepEqual(authz["targetRef"], target) || !reflect.DeepEqual(authz["requiredAuthenticationRefs"],
					[]any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": rule.name}}) {
					t.Fatalf("unexpected route authorization: %v", authz)
				}
				if got := spec("HTTPRoute", rule.route, rule.ns)["parentRefs"]; !reflect.DeepEqual(got,
					[]any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": rule.parent}}) {
					t.Fatalf("invalid route parent: %v", got)
				}
			}
			wantPassword := []any{map[string]any{"matches": []any{map[string]any{
				"path": map[string]any{"type": "Exact", "value": "/api/reset/" + tenant + "/password"}, "method": "POST",
			}}}}
			if got := spec("HTTPRoute", "activation-password", system)["rules"]; !reflect.DeepEqual(got, wantPassword) {
				t.Fatalf("password grant was broadened: %v", got)
			}
			guard := spec("HTTPRoute", "activation-password-deny", system)
			if got := guard["rules"]; !reflect.DeepEqual(got, []any{map[string]any{"matches": []any{map[string]any{
				"path": map[string]any{"type": "PathPrefix", "value": "/api/reset"},
			}}}}) || docs["AuthorizationPolicy/activation-password-deny"] != nil {
				t.Fatalf("unrecognized reset requests fall back to generic provider access: %v", got)
			}
			if provider := spec("MeshTLSAuthentication", "activation-provider", system)["identities"]; !reflect.DeepEqual(provider,
				[]any{"*.serviceaccount.identity.os-mesh.cluster.local"}) {
				t.Fatalf("provider compatibility route failed to require Linkerd mTLS: %v", provider)
			}
			if _, err := renderMeshManifestsInNamespace(t, "user-space-other", false, values, systemserver+"activation-mesh.yaml"); err == nil {
				t.Fatal("a launcher can enroll another tenant's activation routes")
			}
		})
	}
}

const wizardTemplates = "../../../../apps/.olares/config/user/helm-charts/wizard/templates/"

func TestWizardChartInjectsAuthenticatedInboundMeshWithoutChangingImage(t *testing.T) {
	docs, err := renderMeshRelease(t, "wizard-alice", "user-space-alice", false, map[string]any{
		"bfl": map[string]any{"username": "alice"}, "userspace": map[string]any{"userData": "/olares"},
	}, wizardTemplates+"wizard_deploy.yaml", wizardTemplates+"wizard_ingress.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pod := docs["Deployment/wizard"]["spec"].(map[string]any)["template"].(map[string]any)
	annotations := pod["metadata"].(map[string]any)["annotations"].(map[string]any)
	spec := pod["spec"].(map[string]any)
	if annotations["linkerd.io/inject"] != "enabled" ||
		annotations["config.linkerd.io/default-inbound-policy"] != "cluster-authenticated" ||
		annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" ||
		spec["serviceAccountName"] != "bfl-wizard" {
		t.Fatalf("Wizard does not declare its activation mesh posture: %v", annotations)
	}
	container := spec["containers"].([]any)[0].(map[string]any)
	if container["image"] != "beclab/wizard:v1.13.1" {
		t.Fatalf("unexpected Wizard business image: %v", container["image"])
	}
	service := docs["Service/wizard"]["spec"].(map[string]any)
	if service["type"] != "ClusterIP" || service["ports"].([]any)[0].(map[string]any)["nodePort"] != nil {
		t.Fatalf("tenant Wizard exposed a node port: %v", service)
	}
	for key := range docs {
		switch key {
		case "Deployment/wizard", "Service/wizard", "ServiceAccount/bfl-wizard":
		default:
			t.Fatalf("a Wizard without an assigned activation NodePort rendered %s", key)
		}
	}
	docs, err = renderMeshRelease(t, "wizard-alice", "user-space-alice", false, map[string]any{
		"bfl":       map[string]any{"username": "alice"},
		"desktop":   map[string]any{"nodeport": 30180},
		"userspace": map[string]any{"userData": "/olares"},
	}, wizardTemplates+"wizard_deploy.yaml", wizardTemplates+"wizard_ingress.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 3 {
		t.Fatalf("legacy values exposed the tenant Wizard: %v", docs)
	}
}

func TestWizardNodePortPreservesTheActivationBoundary(t *testing.T) {
	const namespace = "user-space-alice"
	values := map[string]any{
		"bfl":       map[string]any{"username": "alice"},
		"userspace": map[string]any{"userData": "/olares"},
	}
	render := func(ns string) (map[string]map[string]any, error) {
		t.Helper()
		return renderMeshRelease(t, "wizard", ns, false, values,
			wizardTemplates+"wizard_deploy.yaml", wizardTemplates+"wizard_ingress.yaml")
	}
	docs, err := render(namespace)
	if err != nil {
		t.Fatal(err)
	}
	spec := func(kind, name string) map[string]any {
		t.Helper()
		doc := docs[kind+"/"+name]
		if doc == nil || doc["metadata"].(map[string]any)["namespace"] != namespace {
			t.Fatalf("missing tenant resource %s/%s", kind, name)
		}
		return doc["spec"].(map[string]any)
	}
	service := spec("Service", "wizard")
	if service["type"] != "NodePort" || service["externalTrafficPolicy"] != nil ||
		!reflect.DeepEqual(service["selector"], map[string]any{"app": "wizard"}) ||
		!reflect.DeepEqual(service["ports"], []any{map[string]any{"protocol": "TCP", "port": 80, "targetPort": 80, "nodePort": 30180}}) {
		t.Fatalf("existing Wizard NodePort changed: %v", service)
	}
	pod := spec("Deployment", "wizard")["template"].(map[string]any)
	podSpec := pod["spec"].(map[string]any)
	if podSpec["serviceAccountName"] != "bfl-wizard" || pod["metadata"].(map[string]any)["annotations"].(map[string]any)["linkerd.io/inject"] != "enabled" {
		t.Fatal("external browser access removed Wizard's mesh identity")
	}
	wizardSelector := map[string]any{"matchLabels": map[string]any{"app": "wizard"}}
	wantIngress := map[string]any{
		"podSelector": wizardSelector,
		"policyTypes": []any{"Ingress"},
		"ingress": []any{map[string]any{
			"ports": []any{map[string]any{"protocol": "TCP", "port": 80}},
		}},
	}
	if actual := spec("NetworkPolicy", "wizard-browser-ingress"); !reflect.DeepEqual(actual, wantIngress) {
		t.Fatalf("browser access escaped the Wizard transport boundary: %v", actual)
	}
	if actual := spec("Server", "wizard-http"); !reflect.DeepEqual(actual, map[string]any{
		"podSelector": wizardSelector, "port": 80, "proxyProtocol": "HTTP/1", "accessPolicy": "deny",
	}) {
		t.Fatalf("Wizard must have a dedicated default-deny HTTP listener: %v", actual)
	}
	authorization := spec("AuthorizationPolicy", "wizard-browser")
	if !reflect.DeepEqual(authorization["targetRef"], map[string]any{
		"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": "wizard-browser",
	}) || !reflect.DeepEqual(authorization["requiredAuthenticationRefs"], []any{}) {
		t.Fatalf("browser access must be authorized only through the Wizard HTTP route: %v", authorization)
	}
	route := spec("HTTPRoute", "wizard-browser")
	if !reflect.DeepEqual(route["parentRefs"], []any{map[string]any{
		"group": "policy.linkerd.io", "kind": "Server", "name": "wizard-http",
	}}) {
		t.Fatalf("browser route attaches outside the Wizard listener: %v", route["parentRefs"])
	}
	wantRules := []any{map[string]any{"matches": []any{map[string]any{
		"path": map[string]any{"type": "PathPrefix", "value": "/"},
	}}}}
	if !reflect.DeepEqual(route["rules"], wantRules) {
		t.Fatalf("Wizard HTTP requests must use one rule with no per-method or path authorization: %v", route["rules"])
	}
	if len(docs) != 7 {
		t.Fatalf("Wizard chart must render only its workload and dedicated HTTP ingress policies: %v", docs)
	}
	const otherNamespace = "user-space-bob"
	policies, err := renderMeshRelease(t, "wizard", otherNamespace, false,
		map[string]any{}, wizardTemplates+"wizard_ingress.yaml")
	if err != nil || len(policies) != len(docs)-3 {
		t.Fatalf("the activation policies require username values: %v", err)
	}
	for key, policy := range policies {
		original := docs[key]
		if original == nil || policy["metadata"].(map[string]any)["namespace"] != otherNamespace ||
			!reflect.DeepEqual(policy["spec"], original["spec"]) {
			t.Errorf("activation policy %s differs by tenant: %v", key, policy)
		}
	}
}

func TestAuthBootstrapIngressContainsOnlyMeshCallers(t *testing.T) {
	const auth = "../../../authelia/.olares/config/user/helm-charts/auth/templates/auth_deploy.yaml"
	docs, err := renderMeshManifestsInNamespace(t, "user-space-alice", false, map[string]any{
		"bfl": map[string]any{"username": "alice"},
	}, auth)
	if err != nil {
		t.Fatal(err)
	}
	np := docs["NetworkPolicy/authelia-app-gateway"]
	if np == nil || np["metadata"].(map[string]any)["namespace"] != "user-system-alice" {
		t.Fatal("bootstrap ingress is missing or crossed the tenant boundary")
	}
	spec := np["spec"].(map[string]any)
	want := map[string]any{
		"podSelector": map[string]any{"matchLabels": map[string]any{"app": "systemserver"}},
		"policyTypes": []any{"Ingress"},
		"ingress": []any{map[string]any{
			"ports": []any{map[string]any{"protocol": "TCP", "port": 9091}},
			"from": []any{
				map[string]any{
					"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "os-gateway"}},
					"podSelector": map[string]any{"matchLabels": map[string]any{
						"gateway.envoyproxy.io/owning-gateway-name":      "app-gateway",
						"gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway",
						"app.kubernetes.io/component":                    "proxy", "app.kubernetes.io/managed-by": "envoy-gateway",
						"linkerd.io/control-plane-ns": "os-mesh",
					}},
				},
				map[string]any{
					"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "user-space-alice"}},
					"podSelector": map[string]any{
						"matchLabels":      map[string]any{"linkerd.io/control-plane-ns": "os-mesh"},
						"matchExpressions": []any{map[string]any{"key": "app", "operator": "In", "values": []any{"authelia", "olares-app", "wizard"}}},
					},
				},
			},
		}},
	}
	if !reflect.DeepEqual(spec, want) {
		t.Fatalf("bootstrap ingress must be complete before readiness and scoped to Auth peers: %v", spec)
	}
}

func TestStrictTenantAuthProxyHTTPGrants(t *testing.T) {
	const chart = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/activation-mesh.yaml"
	render := func(enforce any, grants ...map[string]any) (map[string]map[string]any, error) {
		return renderMeshManifestsInNamespace(t, "user-space-alice", false, map[string]any{
			"bfl": map[string]any{"username": "alice", "authProxyHTTPMesh": map[string]any{"enforce": enforce, "grants": grants}},
		}, chart)
	}
	docs, err := render(true)
	if err != nil {
		t.Fatal(err)
	}
	server := docs["Server/systemserver-existing-9091"]
	if server["spec"].(map[string]any)["accessPolicy"] != "deny" ||
		server["metadata"].(map[string]any)["labels"].(map[string]any)["traffic.olares.io/auth-proxy-http"] != "strict" ||
		docs["HTTPRoute/activation-login"] != nil || docs["AuthorizationPolicy/activation-login"] != nil {
		t.Fatal("an empty strict profile still grants tenant Auth traffic")
	}
	if docs["AuthorizationPolicy/activation-password"] == nil || docs["AuthorizationPolicy/activation-vault"] == nil {
		t.Fatal("9091 enforcement changed existing activation or Vault grants")
	}
	verify := map[string]any{"method": "GET", "path": "/api/verify", "callers": []any{"gateway"}}
	reset := map[string]any{"method": "POST", "path": "/api/reset/alice/password", "callers": []any{"desktop"}}
	docs, err = render(true, verify, reset)
	if err != nil {
		t.Fatal(err)
	}
	checkExactAuthGrant(t, docs, "activation-login", "systemserver-existing-9091", "GET", "/api/verify",
		"app-gateway-proxy", "os-gateway")
	found := false
	for key, doc := range docs {
		if strings.HasPrefix(key, "HTTPRoute/auth-proxy-http-") {
			checkExactAuthGrant(t, docs, doc["metadata"].(map[string]any)["name"].(string),
				"systemserver-existing-9091", "POST", "/api/reset/alice/password", "system-frontend", "user-space-alice")
			found = true
		}
	}
	if !found {
		t.Fatal("explicit desktop grant missing")
	}
	for _, grants := range [][]map[string]any{
		{verify, verify},
		{{"path": "/api/verify", "callers": []any{"gateway"}}},
		{{"method": "GET", "path": "/api/verify", "callers": []any{"desktop"}}},
		{{"method": "GET", "path": "/api/state", "callers": []any{"*"}}},
		{{"method": "GET", "path": "/api/*", "callers": []any{"gateway"}}},
	} {
		if _, err := render(true, grants...); err == nil {
			t.Fatalf("invalid or ambiguous tenant grant accepted: %v", grants)
		}
	}
	if _, err := render(false, verify); err == nil {
		t.Fatal("accepted grants without enabling enforcement")
	}
}

func authControllerDocs(t *testing.T, scope frameworkmesh.LegacyAuth) (map[string]map[string]any, error) {
	t.Helper()
	objs, err := scope.Objects()
	if err != nil {
		return nil, err
	}
	docs := map[string]map[string]any{}
	for _, o := range objs {
		docs[o.GetKind()+"/"+o.GetName()] = o.Object
	}
	addControllerMeshPolicies(t, docs)
	return docs, nil
}

func TestStrictAutheliaBackendHTTPGrants(t *testing.T) {
	const auth = "../../../authelia/.olares/config/cluster/deploy/"
	const guard = "../../../app-gateway/.olares/config/cluster/deploy/http-mesh-admission.yaml"
	render := func(enforce bool, grants ...map[string]any) (map[string]map[string]any, error) {
		var enrollment frameworkmesh.LegacyAuth
		data, err := json.Marshal(map[string]any{"enforce": enforce, "grants": grants})
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(data, &enrollment); err != nil {
			t.Fatal(err)
		}
		docs, err := authControllerDocs(t, enrollment)
		if err != nil {
			return nil, err
		}
		scheme := runtime.NewScheme()
		if err := corev1.AddToScheme(scheme); err != nil {
			t.Fatal(err)
		}
		var inputs []runtime.Object
		if enforce {
			inputs = append(inputs, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: frameworkmesh.AuthEnrollmentName, Namespace: "os-framework", Labels: map[string]string{"app.kubernetes.io/managed-by": "olares-network-policy"}}, Immutable: ptr.To(true)})
		}
		cluster := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, inputs...)}
		workloads, err := renderMeshWithCluster(t, "test", "os-framework", false, map[string]any{"authBackendHTTPMesh": map[string]any{"enforce": !enforce}}, cluster, auth+"auth_backend_deploy.yaml", guard)
		if err != nil {
			return nil, err
		}
		for k, obj := range workloads {
			docs[k] = obj
		}
		return docs, nil
	}
	for _, enforce := range []bool{false, true} {
		docs, err := render(enforce)
		if err != nil {
			t.Fatal(err)
		}
		pod := docs["Deployment/authelia-backend"]["spec"].(map[string]any)["template"].(map[string]any)
		annotations := pod["metadata"].(map[string]any)["annotations"].(map[string]any)
		policy := annotations["config.linkerd.io/default-inbound-policy"]
		guard := docs["ValidatingAdmissionPolicy/olares-http-mesh-pods"]["spec"].(map[string]any)
		variables := guard["variables"].([]any)
		guardWantsStrict := false
		for _, raw := range variables {
			if raw.(map[string]any)["name"] == "strictAuthBackend" {
				guardWantsStrict = true
			}
		}
		if !enforce {
			if policy != "cluster-authenticated" || !guardWantsStrict || docs["Server/auth-backend-http"] != nil {
				t.Fatal("compatibility release enrolled Auth without an explicit opt-in")
			}
			continue
		}
		np := docs["NetworkPolicy/auth-backend-http-mesh"]["spec"].(map[string]any)
		if policy != "deny" || !guardWantsStrict || np["ingress"] != nil ||
			docs["Server/auth-backend-http"]["spec"].(map[string]any)["accessPolicy"] != "deny" ||
			docs["AuthorizationPolicy/auth-backend-verify"] != nil {
			t.Fatal("strict Auth with no grants must default deny")
		}
	}
	verify := map[string]any{"method": "GET", "path": "/api/verify", "tenants": []any{"alice"}}
	docs, err := render(true, verify)
	if err != nil {
		t.Fatal(err)
	}
	checkExactAuthGrant(t, docs, "auth-backend-verify", "auth-backend-http", "GET", "/api/verify",
		"bytetrade-sys-ops", "user-system-alice")
	np := docs["NetworkPolicy/auth-backend-http-mesh"]["spec"].(map[string]any)
	wantIngress := []any{map[string]any{
		"ports": []any{map[string]any{"protocol": "TCP", "port": 9091}, map[string]any{"protocol": "TCP", "port": 4143}},
		"from": []any{map[string]any{
			"namespaceSelector": map[string]any{"matchExpressions": []any{
				map[string]any{"key": "kubernetes.io/metadata.name", "operator": "In", "values": []any{"user-system-alice"}},
			}},
			"podSelector": map[string]any{"matchLabels": map[string]any{"app": "systemserver", "linkerd.io/control-plane-ns": "os-mesh"}},
		}},
	}}
	if !reflect.DeepEqual(np["ingress"], wantIngress) {
		t.Fatalf("Auth backend transport is broader than enrolled tenant proxies: %v", np)
	}
	vaultDocs, err := render(true, map[string]any{"method": "GET", "path": "/api/verify", "vault": true})
	if err != nil {
		t.Fatal(err)
	}
	checkExactAuthGrant(t, vaultDocs, "auth-backend-verify", "auth-backend-http", "GET", "/api/verify", "bfl-vault", "os-framework")
	if _, err := render(true, verify, verify); err == nil {
		t.Fatal("duplicate backend grant accepted")
	}
	if _, err := render(true, map[string]any{"method": "GET", "path": "/api/verify", "tenants": []any{"*"}}); err == nil {
		t.Fatal("wildcard backend caller accepted")
	}
}

func checkExactAuthGrant(t *testing.T, docs map[string]map[string]any, name, server, method, path, account, namespace string) {
	t.Helper()
	for _, kind := range []string{"HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		if docs[kind+"/"+name] == nil {
			t.Fatalf("missing %s/%s", kind, name)
		}
	}
	route := docs["HTTPRoute/"+name]["spec"].(map[string]any)
	wantMatch := []any{map[string]any{"matches": []any{map[string]any{
		"method": method, "path": map[string]any{"type": "Exact", "value": path},
	}}}}
	wantParent := []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": server}}
	if !reflect.DeepEqual(route["rules"], wantMatch) || !reflect.DeepEqual(route["parentRefs"], wantParent) {
		t.Fatalf("broader or unattached HTTP route: %v", route)
	}
	identity := docs["MeshTLSAuthentication/"+name]["spec"].(map[string]any)
	if !reflect.DeepEqual(identity, map[string]any{"identityRefs": []any{
		map[string]any{"kind": "ServiceAccount", "name": account, "namespace": namespace},
	}}) {
		t.Fatalf("unexpected caller identity: %v", identity)
	}
	policy := docs["AuthorizationPolicy/"+name]["spec"].(map[string]any)
	if !reflect.DeepEqual(policy["targetRef"], map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name}) ||
		!reflect.DeepEqual(policy["requiredAuthenticationRefs"], []any{map[string]any{
			"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name,
		}}) {
		t.Fatalf("missing route-scoped mTLS authorization: %v", policy)
	}
}

func TestStrictAuthBackendIsOutsideBroadSystemIngress(t *testing.T) {
	legacy := labels.Set{"app": "authelia-backend", platformMeshControlPlaneLabel: MeshControlPlaneNamespace, "traffic.olares.io/platform-mesh": "true"}
	strict := labels.Set{}
	for k, v := range legacy {
		strict[k] = v
	}
	strict["traffic.olares.io/auth-backend-http"] = "strict"
	policies := BuildPlatformTrafficPolicies("os-framework", nil)
	checked := false
	for _, np := range policies {
		if np.Name != systemServerAutheliaIngressName {
			continue
		}
		sel, err := metav1.LabelSelectorAsSelector(&np.Spec.PodSelector)
		if err != nil {
			t.Fatal(err)
		}
		if sel.Matches(legacy) {
			checked = true
			if sel.Matches(strict) {
				t.Fatalf("legacy Auth policy %s selects the strict workload", np.Name)
			}
		}
	}
	if !checked {
		t.Fatal("missing compatibility workload policy")
	}
	policy := netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: "os-framework", Name: "auth-backend-http-mesh",
		Labels: map[string]string{RouteControlManagedByLabel: "Helm", RouteControlComponentLabel: "auth-backend-http-mesh"}}}
	if !IsAppServiceManagedExternalNP(&policy) {
		t.Fatal("the security controller may sweep the Helm Auth backend policy")
	}
	policy.Namespace = "user-system-alice"
	if IsAppServiceManagedExternalNP(&policy) {
		t.Fatal("a tenant policy claimed the framework Helm exception")
	}
}

func TestVaultHTTPGrantBoundariesAtBothHops(t *testing.T) {
	const tenant = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/activation-mesh.yaml"
	const framework = vaultControllerPolicies
	const launcher = "../../../bfl/.olares/config/launcher/templates/bfl-vault-rpc-mtls.yaml"
	for _, postOnly := range []bool{false, true} {
		docs, err := renderMeshManifestsInNamespace(t, "user-space-alice", false, map[string]any{
			"bfl":              map[string]any{"username": "alice", "prepareAPIMesh": true, "vaultRPCPostOnly": postOnly},
			"vaultRPCPostOnly": postOnly,
		}, tenant, framework, launcher)
		if err != nil {
			t.Fatal(err)
		}
		for routeName, serverName := range map[string]string{"activation-vault": "systemserver-existing-3000", "vault-public-rpc": "vault-public-rpc"} {
			route := docs["HTTPRoute/"+routeName]["spec"].(map[string]any)
			matches := []any{}
			for _, path := range []string{"/server", "/server/"} {
				match := map[string]any{"path": map[string]any{"type": "Exact", "value": path}}
				if postOnly {
					match["method"] = "POST"
				}
				matches = append(matches, match)
			}
			if !reflect.DeepEqual(route["rules"], []any{map[string]any{"matches": matches}}) {
				t.Fatalf("Vault route has an unexpected path or method: %v", route)
			}
			if docs["Server/"+serverName]["spec"].(map[string]any)["accessPolicy"] != "deny" ||
				!reflect.DeepEqual(route["parentRefs"], []any{map[string]any{
					"group": "policy.linkerd.io", "kind": "Server", "name": serverName,
				}}) {
				t.Fatalf("Vault route does not use its default-deny Server: %v", route)
			}
		}
		if docs["AuthorizationPolicy/activation-password"] == nil || docs["AuthorizationPolicy/vault-rpc-alice"] == nil {
			t.Fatal("Vault rollout removed the activation or tenant Vault trust binding")
		}
	}
}

func TestVaultDeploymentRollsAfterFrameworkMeshActivation(t *testing.T) {
	const vault = "../../../vault/.olares/config/cluster/deploy/vault_server_deploy.yaml"
	var previous map[string]any
	for _, strict := range []bool{false, true} {
		docs, err := renderMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{"strict": strict}}, vault)
		if err != nil {
			t.Fatal(err)
		}
		template := docs["Deployment/vault-server"]["spec"].(map[string]any)["template"].(map[string]any)
		annotations := template["metadata"].(map[string]any)["annotations"].(map[string]any)
		if (annotations["traffic.olares.io/mesh-ready"] == "true") != strict ||
			annotations["linkerd.io/inject"] != "enabled" || annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
			t.Fatalf("unexpected Vault mesh stage strict=%t: %v", strict, annotations)
		}
		pod := template["spec"].(map[string]any)
		storage := map[string]any{"volumes": pod["volumes"], "serviceAccountName": pod["serviceAccountName"], "service": docs["Service/vault-server"]["spec"]}
		if storage["serviceAccountName"] != "bfl-vault" || (strict && !reflect.DeepEqual(previous, storage)) {
			t.Fatalf("Vault mesh stage changed identity, storage or service: %v", storage)
		}
		previous = storage
	}
}

func TestVaultAndFilesLegacyUpgradeUsesTheObservedInjectorAndRetainsEnrollment(t *testing.T) {
	const marker = `traffic.olares.io/mesh-ready: "true"`
	const vaultFile = "templates/vault_server_deploy.yaml"
	const filesFile = "templates/files_deploy.yaml"
	bundle := &chart.Chart{Metadata: &chart.Metadata{Name: "mesh-rollout"}}
	for file, path := range map[string]string{
		vaultFile: "../../../vault/.olares/config/cluster/deploy/vault_server_deploy.yaml",
		filesFile: "../../../files/.olares/config/cluster/deploy/files_deploy.yaml",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		bundle.Templates = append(bundle.Templates, &chart.File{Name: file, Data: data})
	}
	values, err := chartutil.ToRenderValues(bundle, map[string]any{"rootPath": "/olares"},
		chartutil.ReleaseOptions{Name: "os-framework", Namespace: "os-framework", IsUpgrade: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{appsv1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	for _, phase := range []string{"ready", "stale", "unavailable", "already enrolled"} {
		t.Run(phase, func(t *testing.T) {
			injector := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: "linkerd-proxy-injector", Namespace: "os-mesh", Generation: 2},
				Status:     appsv1.DeploymentStatus{ObservedGeneration: 2, ReadyReplicas: 1, UpdatedReplicas: 1},
			}
			vault := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "vault-server", Namespace: "os-framework"}}
			files := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "files", Namespace: "os-framework"}}
			switch phase {
			case "stale":
				injector.Status.ObservedGeneration--
			case "unavailable", "already enrolled":
				injector.Status.ReadyReplicas = 0
			}
			if phase == "already enrolled" {
				vault.Spec.Template.Annotations = map[string]string{"traffic.olares.io/mesh-ready": "true"}
				files.Spec.Template.Annotations = map[string]string{"traffic.olares.io/mesh-ready": "true"}
			}
			kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, injector, vault, files)}
			rendered, err := engine.RenderWithClientProvider(bundle, values, kube)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{vaultFile, filesFile} {
				if got := strings.Contains(rendered[bundle.Name()+"/"+file], marker); got != (phase == "ready" || phase == "already enrolled") {
					t.Errorf("incorrect rollout marker in %s: %t", file, got)
				}
			}
		})
	}
}

func TestProviderHTTPMeshRequiresTheCanonicalRouteAndNamedCaller(t *testing.T) {
	const chart = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/"
	const prefix = "HTTPRoute/systemserver-provider-"
	image := "beclab/system-server@sha256:" + strings.Repeat("a", 64)
	render := func(scope, receiver string, enforce bool, grants ...map[string]any) (map[string]map[string]any, error) {
		return renderMeshManifestsInNamespace(t, scope, false, map[string]any{
			"meshSystemServerImage": receiver,
			"bfl":                   map[string]any{"username": "alice", "providerHTTPMesh": map[string]any{"enforce": enforce, "grants": grants}},
		}, chart+"activation-mesh.yaml", chart+"systemserver_deploy.yaml")
	}
	compat, err := render("user-space-alice", "", false)
	if err != nil {
		t.Fatal(err)
	}
	closed, err := render("user-space-alice", image, true)
	if err != nil {
		t.Fatal(err)
	}
	checkExactAuthGrant(t, closed, "activation-password", "systemserver-existing-28080", "POST",
		"/api/reset/alice/password", "bytetrade-controller", "user-space-alice")
	for _, name := range []string{"HTTPRoute/activation-password-deny", "MeshTLSAuthentication/activation-password", "AuthorizationPolicy/activation-password"} {
		if !reflect.DeepEqual(compat[name], closed[name]) {
			t.Fatalf("Provider cutover changed the reserved BFL activation rule %s", name)
		}
	}
	guard := closed["HTTPRoute/activation-provider"]
	server := closed["Server/systemserver-existing-28080"]["spec"].(map[string]any)
	if server["accessPolicy"] != "deny" || server["port"] != 28080 ||
		guard["metadata"].(map[string]any)["labels"].(map[string]any)["traffic.olares.io/provider-http"] != "strict" ||
		closed["AuthorizationPolicy/activation-provider"] != nil || closed["MeshTLSAuthentication/activation-provider"] != nil {
		t.Fatal("strict mode retained the compatibility wildcard or an open listener")
	}
	if compat["AuthorizationPolicy/activation-provider"] == nil || compat["MeshTLSAuthentication/activation-provider"] == nil {
		t.Fatal("compatibility mode lost its legacy providers")
	}
	for _, docs := range []map[string]map[string]any{closed, compat} {
		for key := range docs {
			if strings.HasPrefix(key, prefix) {
				t.Fatalf("empty Provider inventory created a grant: %s", key)
			}
		}
	}
	pod := closed["Deployment/system-server"]["spec"].(map[string]any)["template"].(map[string]any)
	container := pod["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if container["image"] != image || !reflect.DeepEqual(container["command"], []any{"/system-server", "-v", "6", "--provider-http-mesh-tenant=alice"}) {
		t.Fatalf("strict route can start without the matching Provider dispatcher: %v", container["command"])
	}

	caller := map[string]any{"name": "system-frontend", "namespace": "user-space-alice"}
	grant := map[string]any{"provider": "os-framework/appstore-svc", "method": "GET", "path": "/api/status", "callers": []any{caller}}
	docs, err := render("user-space-alice", image, true, grant)
	if err != nil {
		t.Fatal(err)
	}
	routes := 0
	for key, doc := range docs {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		routes++
		name := strings.TrimPrefix(key, "HTTPRoute/")
		spec := doc["spec"].(map[string]any)
		wantMatch := map[string]any{
			"path": map[string]any{"type": "Exact", "value": "/api/status"}, "method": "GET",
			"headers": []any{map[string]any{"name": "X-Provider-Proxy", "type": "Exact", "value": "ref:v1/os-framework/appstore-svc"}},
		}
		if !reflect.DeepEqual(spec["rules"], []any{map[string]any{"matches": []any{wantMatch}}}) ||
			!reflect.DeepEqual(docs["MeshTLSAuthentication/"+name]["spec"], map[string]any{"identityRefs": []any{
				map[string]any{"kind": "ServiceAccount", "name": caller["name"], "namespace": caller["namespace"]},
			}}) {
			t.Fatalf("Provider route or authentication has the wrong scope: %v", spec)
		}
		policy := docs["AuthorizationPolicy/"+name]["spec"].(map[string]any)
		if !reflect.DeepEqual(policy["targetRef"], map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name}) ||
			!reflect.DeepEqual(policy["requiredAuthenticationRefs"], []any{
				map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name},
			}) {
			t.Fatal("Provider permission must only authorize its own route")
		}
	}
	if routes != 1 {
		t.Fatalf("got %d Provider routes, want one", routes)
	}
	rollback, err := render("user-space-alice", image, false)
	if err != nil {
		t.Fatal(err)
	}
	for key, before := range compat {
		if key != "Deployment/system-server" && !reflect.DeepEqual(rollback[key], before) {
			t.Fatalf("compatibility policy was not restored: %s", key)
		}
	}
	if len(rollback) != len(compat) {
		t.Fatal("rollback retained strict Provider policy objects")
	}
	rollbackPod := rollback["Deployment/system-server"]["spec"].(map[string]any)["template"].(map[string]any)
	rollbackContainer := rollbackPod["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if rollbackContainer["image"] != image || !reflect.DeepEqual(rollbackContainer["command"], []any{"/system-server", "-v", "6"}) {
		t.Fatal("rollback should disable strict dispatch without changing the receiver image")
	}
	for field, value := range map[string]any{
		"provider": "appstore-svc", "path": "/api/reset/alice/password",
		"method": "", "callers": []any{map[string]any{"name": "*", "namespace": "user-space-alice"}},
	} {
		invalid := make(map[string]any, len(grant))
		for k, v := range grant {
			invalid[k] = v
		}
		invalid[field] = value
		if _, err := render("user-space-alice", image, true, invalid); err == nil {
			t.Fatalf("accepted invalid Provider field %s", field)
		}
	}
	if _, err := render("user-space-alice", image, true, grant, grant); err == nil {
		t.Fatal("accepted two policies for the same Provider match")
	}
	if _, err := render("user-space-alice", "", true, grant); err == nil {
		t.Fatal("enforced Provider profile accepted the default receiver")
	}
	if _, err := render("user-space-alice", image, false, grant); err == nil {
		t.Fatal("accepted unused Provider grants in compatibility mode")
	}
	if _, err := render("user-space-bob", image, true, grant); err == nil {
		t.Fatal("another tenant can render Alice's Provider policy")
	}
}

func TestHTTPMeshNetworkPolicyWriterGuardIsScopedToEnrolledIngress(t *testing.T) {
	const guard = "../../../../build/base-package/wizard/config/network-policy-controller.yaml"
	docs, err := renderMeshManifestsInNamespace(t, "os-framework", false, map[string]any{}, guard)
	if err != nil {
		t.Fatal(err)
	}
	const name = "olares-network-policy"
	policy := docs["ValidatingAdmissionPolicy/"+name]["spec"].(map[string]any)
	binding := docs["ValidatingAdmissionPolicyBinding/"+name]["spec"].(map[string]any)
	const label = "traffic.olares.io/http-mesh-convergence"
	var match, allow string
	for _, raw := range policy["variables"].([]any) {
		v := raw.(map[string]any)
		if v["name"] == "enrolledIngress" {
			match = v["expression"].(string)
		}
	}
	for _, raw := range policy["validations"].([]any) {
		expression := raw.(map[string]any)["expression"].(string)
		if strings.HasPrefix(expression, "!variables.enrolledIngress ||") {
			allow = expression
		}
	}
	rules := policy["matchConstraints"].(map[string]any)["resourceRules"].([]any)[0].(map[string]any)
	if policy["failurePolicy"] != "Fail" || binding["policyName"] != name ||
		!reflect.DeepEqual(binding["validationActions"], []any{"Deny", "Audit"}) ||
		rules["resources"].([]any)[0] != "networkpolicies" ||
		!slices.Contains(rules["operations"].([]any), any("DELETE")) ||
		!strings.Contains(match, label) || !strings.Contains(match, "object.spec.ingress") ||
		!strings.Contains(match, "oldObject.metadata.name == 'olares-http-mesh'") ||
		!strings.Contains(allow, "system:serviceaccount:os-framework:os-internal") ||
		!strings.Contains(allow, "authentication.kubernetes.io/pod-name") {
		t.Fatal("expected scoped ingress and replacement protection with a bound platform writer")
	}
}
