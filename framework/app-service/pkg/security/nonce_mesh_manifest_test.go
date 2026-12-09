package security

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func renderNonceManifests(t *testing.T, namespace, tenant string, paths ...string) map[string]map[string]any {
	t.Helper()
	return renderNonceReleaseManifests(t, chartutil.ReleaseOptions{
		Namespace: namespace, Name: "nonce-test", Revision: 1, IsInstall: true,
	}, tenant, paths...)
}

func renderNonceReleaseManifests(t *testing.T, release chartutil.ReleaseOptions, tenant string, paths ...string) map[string]map[string]any {
	t.Helper()
	return renderNamespacedChartManifests(t, release, map[string]any{"rootPath": "/olares", "bfl": map[string]any{"username": tenant}}, paths...)
}

func renderNamespacedChartManifests(t *testing.T, release chartutil.ReleaseOptions, input map[string]any, paths ...string) map[string]map[string]any {
	t.Helper()
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "nonce-contract"}}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + filepath.Base(path), Data: data})
	}
	values, err := chartutil.ToRenderValues(c, input, release, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := engine.Render(c, values)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		projected, err := projectedYAML(path, release.Namespace, "os-internal", input)
		if err != nil {
			t.Fatal(err)
		}
		files["controller/"+filepath.Base(path)] = projected
	}
	docs := map[string]map[string]any{}
	for _, text := range files {
		d := yaml.NewDecoder(strings.NewReader(text))
		for {
			var doc map[string]any
			err := d.Decode(&doc)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(doc) == 0 {
				continue
			}
			meta := doc["metadata"].(map[string]any)
			key := doc["kind"].(string) + "/" + meta["name"].(string)
			if doc["kind"] == "Role" || doc["kind"] == "RoleBinding" {
				key = doc["kind"].(string) + "/" + meta["namespace"].(string) + "/" + meta["name"].(string)
			}
			if docs[key] != nil {
				t.Fatal("duplicate resource", key)
			}
			docs[key] = doc
		}
	}
	addControllerMeshPolicies(t, docs)
	return docs
}

func TestNonceMeshIdentityAndTenantBinding(t *testing.T) {
	for _, tenant := range []string{"alice", "bob"} {
		t.Run(tenant, func(t *testing.T) {
			docs := renderNonceManifests(t, "user-space-"+tenant, tenant, "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/nonce-mesh.yaml",
				"../../../system-server/.olares/config/user/helm-charts/systemserver/templates/systemserver_deploy.yaml")
			for _, doc := range docs {
				meta := doc["metadata"].(map[string]any)
				if ns, ok := meta["namespace"]; ok && ns != "user-system-"+tenant {
					t.Fatal("cross-tenant resource")
				}
			}
			pod := docs["Deployment/system-server"]["spec"].(map[string]any)["template"].(map[string]any)
			ann := pod["metadata"].(map[string]any)["annotations"].(map[string]any)
			if ann["config.linkerd.io/default-inbound-policy"] != "deny" || ann["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
				t.Fatal("system-server deployment can fail open")
			}
			if ann["linkerd.io/inject"] != "enabled" || ann["traffic.olares.io/auth-proxy-context-version"] != "1" {
				t.Fatal("fresh tenant would not enroll its tenant-bound Auth proxy")
			}
			declared := map[any]bool{}
			for _, container := range pod["spec"].(map[string]any)["containers"].([]any) {
				c := container.(map[string]any)
				for _, port := range c["ports"].([]any) {
					declared[port.(map[string]any)["containerPort"]] = true
				}
				if c["name"] == "system-server" {
					if c["image"] != "beclab/system-server@sha256:6810c67889b9825f1199334df993bd575d242cfdbb1106566ae0669eb5c6118c" {
						t.Fatalf("mesh enrollment needs the verified nonce receiver image, got %v", c["image"])
					}
					enrolled := false
					for _, env := range c["env"].([]any) {
						e := env.(map[string]any)
						if e["name"] == "NONCE_AUTHORIZATION_MODE" && e["value"] == "linkerd" {
							enrolled = true
						}
					}
					if !enrolled {
						t.Fatal("mesh-only handler not explicitly enrolled")
					}
				}
			}
			for key, doc := range docs {
				if strings.HasPrefix(key, "Server/") && !declared[doc["spec"].(map[string]any)["port"]] {
					t.Fatalf("Linkerd Server port not declared on Pod: %s", key)
				}
			}
			server := docs["Server/systemserver-api"]["spec"].(map[string]any)
			if server["accessPolicy"] != "deny" || server["port"] != 80 || server["proxyProtocol"] != "HTTP/1" {
				t.Fatal("nonce port does not fail closed")
			}
			policy := docs["NetworkPolicy/olares-systemserver-bootstrap-mesh-ingress"]["spec"].(map[string]any)
			peer := func(namespace, app string) map[string]any {
				return map[string]any{
					"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": namespace}},
					"podSelector":       map[string]any{"matchLabels": map[string]any{"app": app, "linkerd.io/control-plane-ns": "os-mesh"}},
				}
			}
			if !reflect.DeepEqual(policy, map[string]any{
				"podSelector": map[string]any{"matchLabels": map[string]any{"app": "systemserver", "linkerd.io/control-plane-ns": "os-mesh"}},
				"policyTypes": []any{"Ingress"},
				"ingress": []any{map[string]any{
					"from":  []any{peer("os-framework", "authelia-backend"), peer("user-space-"+tenant, "olares-app")},
					"ports": []any{map[string]any{"port": 4143, "protocol": "TCP"}},
				}},
			}) {
				t.Fatal("bootstrap transport must admit only the meshed callers for this tenant")
			}
			if !reflect.DeepEqual(server["podSelector"], map[string]any{"matchLabels": map[string]any{"app": "systemserver"}}) {
				t.Fatal("wrong protected workload")
			}
			for _, name := range []string{"systemserver-nonce", "systemserver-api-existing"} {
				route := docs["HTTPRoute/"+name]["spec"].(map[string]any)
				if !reflect.DeepEqual(route["parentRefs"], []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "systemserver-api"}}) {
					t.Fatal("route detached from protected port")
				}
				authz := docs["AuthorizationPolicy/"+name]["spec"].(map[string]any)
				if !reflect.DeepEqual(authz["targetRef"], map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name}) {
					t.Fatal("server-wide authorization can bypass nonce restriction")
				}
				if !reflect.DeepEqual(authz["requiredAuthenticationRefs"], []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name}}) {
					t.Fatal("identity requirement missing")
				}
			}
			nonce := docs["HTTPRoute/systemserver-nonce"]["spec"].(map[string]any)
			if !reflect.DeepEqual(nonce["rules"], []any{map[string]any{"matches": []any{map[string]any{"path": map[string]any{"type": "Exact", "value": "/permission/v1alpha1/nonce"}, "method": "GET"}}}}) {
				t.Fatal("nonce variants may fall through to generic route")
			}
			identity := docs["MeshTLSAuthentication/systemserver-nonce"]["spec"].(map[string]any)
			if !reflect.DeepEqual(identity, map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "name": "os-internal", "namespace": "os-framework"}}}) {
				t.Fatal("nonce authorization must match the installed Authelia account")
			}
			if docs["ClusterRoleBinding/systemserver-nonce-reviewer-"+tenant] != nil {
				t.Fatal("obsolete TokenReview permission retained")
			}
			existing := docs["HTTPRoute/systemserver-api-existing"]["spec"].(map[string]any)
			var matches []any
			for _, path := range []string{
				"/permission/v2alpha1/register", "/permission/v2alpha1/unregister",
				"/provider/v2alpha1/register", "/provider/v2alpha1/unregister",
			} {
				matches = append(matches, map[string]any{"path": map[string]any{"type": "Exact", "value": path}, "method": "POST"})
			}
			if !reflect.DeepEqual(existing["rules"], []any{map[string]any{"matches": matches}}) {
				t.Fatal("the registry compatibility route does not match exactly the supported POST operations")
			}
			checkRegistryInstallerIdentity(t, docs)
			for _, port := range []string{"6379", "27017", "5432", "4222", "3010", "4568", "8080"} {
				server := docs["Server/systemserver-existing-"+port]["spec"].(map[string]any)
				if server["accessPolicy"] != "cluster-authenticated" {
					t.Fatal("other listener compatibility lost")
				}
			}

		})
	}
}

func TestTenantNATSMeshKeepsServerFirstTrafficIntercepted(t *testing.T) {
	for _, tenant := range []string{"alice", "bob"} {
		t.Run(tenant, func(t *testing.T) {
			namespace := "user-system-" + tenant
			docs := renderNonceManifests(t, "user-space-"+tenant, tenant,
				"../../../system-server/.olares/config/user/helm-charts/systemserver/templates/nonce-mesh.yaml",
				"../../../system-server/.olares/config/user/helm-charts/systemserver/templates/systemserver_deploy.yaml",
				"../../../../platform/tapr/.olares/config/user/helm-charts/nats/templates/deployment.yaml")
			service := docs["Service/nats"]
			ports := service["spec"].(map[string]any)["ports"].([]any)
			want := []any{map[string]any{"name": "nats", "protocol": "TCP", "appProtocol": "linkerd.io/opaque", "port": 4222, "targetPort": 4222}}
			if service["metadata"].(map[string]any)["namespace"] != namespace || !reflect.DeepEqual(ports, want) {
				t.Fatalf("unexpected tenant NATS Service: %v", service)
			}
			server := docs["Server/systemserver-existing-4222"]["spec"].(map[string]any)
			if server["proxyProtocol"] != "opaque" || server["port"] != 4222 || server["accessPolicy"] != "cluster-authenticated" {
				t.Fatalf("NATS requires authenticated opaque TCP: %v", server)
			}
			nonce := docs["Server/systemserver-api"]["spec"].(map[string]any)
			if nonce["proxyProtocol"] != "HTTP/1" || nonce["accessPolicy"] != "deny" {
				t.Fatalf("NATS configuration changed strict nonce boundary: %v", nonce)
			}
		})
	}
}

const authReleaseImage = "beclab/auth@sha256:8a5bdae388721789edc5ae815349e49b5bacee5c10548e14a58c1983dadbcdb7"

func TestAutheliaColdStartUsesCompatibleLLDAPIdentity(t *testing.T) {
	docs := renderNonceManifests(t, "os-framework", "alice",
		"../../../authelia/.olares/config/cluster/deploy/auth_backend_identity.yaml",
		"../../../authelia/.olares/config/cluster/deploy/auth_backend_deploy.yaml")
	spec := docs["Deployment/authelia-backend"]["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	pod := docs["Deployment/authelia-backend"]["spec"].(map[string]any)["template"].(map[string]any)
	if pod["metadata"].(map[string]any)["annotations"].(map[string]any)["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
		t.Fatal("database init can start before its mesh proxy")
	}
	var authImage string
	for _, container := range spec["containers"].([]any) {
		c := container.(map[string]any)
		if c["name"] == "authelia" {
			authImage, _ = c["image"].(string)
			break
		}
	}
	if authImage != authReleaseImage {
		t.Fatalf("cold-start Authelia image = %q, want %q", authImage, authReleaseImage)
	}

	if spec["serviceAccountName"] != "os-internal" || spec["serviceAccount"] != "os-internal" {
		t.Fatal("fresh Authelia must use the identity supported by the bundled LLDAP")
	}
	role := docs["ClusterRole/authelia-backend"]
	want := []any{
		map[string]any{"apiGroups": []any{"app.bytetrade.io"}, "resources": []any{"applications"}, "verbs": []any{"list"}},
		map[string]any{"apiGroups": []any{"iam.kubesphere.io"}, "resources": []any{"users"}, "verbs": []any{"list"}},
		map[string]any{"apiGroups": []any{""}, "resources": []any{"nodes"}, "verbs": []any{"list"}},
		map[string]any{"apiGroups": []any{"authentication.k8s.io"}, "resources": []any{"tokenreviews"}, "verbs": []any{"create"}},
	}
	if !reflect.DeepEqual(role["rules"], want) {
		t.Fatal("Authelia RBAC expanded beyond source call inventory")
	}
	if docs["ClusterRoleBinding/authelia-backend"]["roleRef"].(map[string]any)["name"] != "authelia-backend" {
		t.Fatal("shared or administrator binding")
	}
	for namespace, name := range map[string]string{"os-platform": "lldap-credentials", "kubesphere-system": "redis-secret"} {
		rules := docs["Role/"+namespace+"/authelia-backend"]["rules"]
		if !reflect.DeepEqual(rules, []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "resourceNames": []any{name}, "verbs": []any{"get"}}}) {
			t.Fatal("Secret access is not restricted to the source inventory")
		}
		binding := docs["RoleBinding/"+namespace+"/authelia-backend"]
		if !reflect.DeepEqual(binding["subjects"], []any{map[string]any{"kind": "ServiceAccount", "name": "authelia-backend", "namespace": "os-framework"}}) {
			t.Fatal("Secret role bound to wrong identity")
		}
	}
	for _, volume := range spec["volumes"].([]any) {
		v := volume.(map[string]any)
		if v["name"] == "nonce-credential" {
			t.Fatal("Authelia still requires a new nonce token")
		}
	}
}

func TestDirectAuthPublishesGatewayVerificationPort(t *testing.T) {
	const namespace = "os-framework"
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	record := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "olares-framework-policy", Namespace: namespace},
		Data:       map[string]string{"inventory": `{"directAuth":true}`},
	}
	cluster := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, record)}
	docs, err := renderMeshWithCluster(t, "auth", namespace, true, map[string]any{}, cluster,
		"../../../authelia/.olares/config/cluster/deploy/auth_backend_deploy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	template := docs["Deployment/authelia-backend"]["spec"].(map[string]any)["template"].(map[string]any)
	for _, container := range template["spec"].(map[string]any)["containers"].([]any) {
		c := container.(map[string]any)
		if c["name"] != "authelia" {
			continue
		}
		want := map[string]any{"name": "verify", "containerPort": 9092}
		found := false
		for _, port := range c["ports"].([]any) {
			found = found || reflect.DeepEqual(port, want)
		}
		if !found || c["image"] != authReleaseImage {
			t.Fatalf("Authelia image %v, ports %v; want release digest and verify on 9092", c["image"], c["ports"])
		}
		ports := docs["Service/authelia-entry-verify"]["spec"].(map[string]any)["ports"].([]any)
		if len(ports) != 1 {
			t.Fatalf("unexpected verification Service ports: %v", ports)
		}
		port := ports[0].(map[string]any)
		if port["name"] != "verify" || port["port"] != 9092 || port["targetPort"] != 9092 {
			t.Fatalf("verification Service does not match the receiver: %v", port)
		}
		return
	}
	t.Fatal("Authelia container missing")
}

func TestPackagedChartRetiresTenantProxyWithoutImageOverrides(t *testing.T) {
	docs, err := renderMeshManifests(t, map[string]any{},
		"../../.olares/config/cluster/deploy/appservice_deploy.yaml",
		"../../../app-gateway/.olares/config/cluster/deploy/direct-auth-admission.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const name = "olares-retired-tenant-proxy"
	policy := docs["ValidatingAdmissionPolicy/"+name]
	binding := docs["ValidatingAdmissionPolicyBinding/"+name]
	if policy == nil || binding == nil || policy["spec"].(map[string]any)["failurePolicy"] != "Fail" {
		t.Fatal("missing fail-closed tenant proxy admission")
	}
	spec := binding["spec"].(map[string]any)
	if spec["policyName"] != name || !reflect.DeepEqual(spec["validationActions"], []any{"Deny", "Audit"}) {
		t.Fatal("tenant proxy admission is not enforced", spec)
	}
	pod := docs["StatefulSet/app-service"]["spec"].(map[string]any)["template"].(map[string]any)
	for _, item := range pod["spec"].(map[string]any)["containers"].([]any) {
		container := item.(map[string]any)
		if container["name"] != "app-service" {
			continue
		}
		for _, env := range container["env"].([]any) {
			if reflect.DeepEqual(env, map[string]any{"name": "OLARES_TENANT_PROXY", "value": "retired"}) {
				return
			}
		}
	}
	t.Fatal("app-service would reconcile policies for the retired tenant proxy")
}

type activationLookupClient struct {
	dynamic.Interface
}

func (c activationLookupClient) GetClientFor(version, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	gv, err := schema.ParseGroupVersion(version)
	if err != nil {
		return nil, false, err
	}
	return c.Resource(gv.WithResource(strings.ToLower(kind) + "s")), true, nil
}

func TestActivationChartsRetainOnlyTheLiveAutheliaCaller(t *testing.T) {
	files := []struct{ namespace, path string }{
		{"os-framework", "../../../authelia/.olares/config/cluster/deploy/auth_backend_deploy.yaml"},
		{"user-space-alice", "../../../bfl/.olares/config/launcher/templates/bfl-api-mtls.yaml"},
		{"user-space-alice", "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/nonce-mesh.yaml"},
	}
	for _, account := range []string{"authelia-backend", "os-internal", "other"} {
		t.Run(account, func(t *testing.T) {
			scheme := runtime.NewScheme()
			for _, add := range []func(*runtime.Scheme) error{appsv1.AddToScheme, corev1.AddToScheme} {
				if err := add(scheme); err != nil {
					t.Fatal(err)
				}
			}
			deploy := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: "authelia-backend", Namespace: "os-framework"},
				Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{ServiceAccountName: account}}},
			}
			kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, deploy, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "os-framework", Name: "olares-framework-policy"}, Data: map[string]string{"phase": "strict-api"}})}
			for _, file := range files {
				data, err := os.ReadFile(file.path)
				if err != nil {
					t.Fatal(err)
				}
				ch := &chart.Chart{Metadata: &chart.Metadata{Name: "activation"}, Templates: []*chart.File{
					{Name: "templates/test.yaml", Data: data},
				}}
				values, err := chartutil.ToRenderValues(ch, map[string]any{
					"rootPath": "/olares", "bfl": map[string]any{"username": "alice", "prepareAPIMesh": true},
					"appServiceAPI": map[string]any{"strict": true},
				}, chartutil.ReleaseOptions{Name: "activation", Namespace: file.namespace}, nil)
				if err != nil {
					t.Fatal(err)
				}
				rendered, err := engine.RenderWithClientProvider(ch, values, kube)
				if file.namespace != "os-framework" {
					var text string
					text, err = projectedYAML(file.path, file.namespace, account, map[string]any{"bfl": map[string]any{"username": "alice", "prepareAPIMesh": true}})
					rendered = map[string]string{"activation/templates/test.yaml": text}
				}
				if account == "other" {
					if err == nil || !strings.Contains(err.Error(), "unexpected ServiceAccount") {
						t.Fatalf("chart %s accepted unknown identity: %v", file.path, err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				decoder := yaml.NewDecoder(strings.NewReader(rendered["activation/templates/test.yaml"]))
				found := false
				for {
					var obj struct {
						Kind     string
						Metadata struct{ Name string }
						Spec     struct {
							Template struct {
								Metadata struct{ Annotations map[string]string }
								Spec     struct {
									ServiceAccountName string `yaml:"serviceAccountName"`
								}
							}
							Identities []struct{ Name, Namespace string } `yaml:"identityRefs"`
						}
					}
					if err := decoder.Decode(&obj); err == io.EOF {
						break
					} else if err != nil {
						t.Fatal(err)
					}
					if obj.Kind == "Deployment" && obj.Metadata.Name == "authelia-backend" {
						found = obj.Spec.Template.Spec.ServiceAccountName == account
						if obj.Spec.Template.Metadata.Annotations["traffic.olares.io/mesh-ready"] != "true" {
							t.Fatal("Authelia must roll once the Linkerd injector is ready")
						}
					}
					if obj.Kind == "MeshTLSAuthentication" && (obj.Metadata.Name == "systemserver-nonce" || obj.Metadata.Name == "bfl-api-user-info") {
						var callers []string
						for _, ref := range obj.Spec.Identities {
							if ref.Namespace == "os-framework" {
								callers = append(callers, ref.Name)
							}
						}
						found = reflect.DeepEqual(callers, []string{account})
					}
				}
				if !found {
					t.Fatalf("chart %s did not select exactly %s in os-framework", file.path, account)
				}
			}
		})
	}
}

func checkRegistryInstallerIdentity(t *testing.T, docs map[string]map[string]any) {
	t.Helper()
	const name = "systemserver-api-existing"
	auth, policy := docs["MeshTLSAuthentication/"+name], docs["AuthorizationPolicy/"+name]
	if !reflect.DeepEqual(auth["spec"], map[string]any{"identityRefs": []any{
		map[string]any{"kind": "ServiceAccount", "name": "os-internal", "namespace": "os-framework"},
	}}) {
		t.Fatalf("registry requires exactly the framework installer identity: %v", auth)
	}
	if !reflect.DeepEqual(policy["spec"], map[string]any{
		"targetRef": map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name},
		"requiredAuthenticationRefs": []any{
			map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name},
		},
	}) {
		t.Fatalf("registry authorization must select its own route and identity: %v", policy)
	}
}

func TestSystemServerRegistryInstallerIdentityAcrossInstallAndUpgrade(t *testing.T) {
	const nonceTemplate = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/nonce-mesh.yaml"
	installed := renderNonceManifests(t, "user-space-alice", "alice", nonceTemplate)
	upgraded := renderNonceReleaseManifests(t, chartutil.ReleaseOptions{
		Namespace: "user-space-alice", Name: "nonce-test", Revision: 2, IsUpgrade: true,
	}, "alice", nonceTemplate)
	checkRegistryInstallerIdentity(t, installed)
	checkRegistryInstallerIdentity(t, upgraded)
	if !reflect.DeepEqual(installed, upgraded) {
		t.Fatal("the upgrade must preserve the registry resource names and the independent nonce policy")
	}

	const appServiceTemplate = "../../.olares/config/cluster/deploy/appservice_deploy.yaml"
	framework, err := renderMeshManifests(t, map[string]any{}, appServiceTemplate)
	if err != nil {
		t.Fatal(err)
	}
	pod := framework["StatefulSet/app-service"]["spec"].(map[string]any)["template"].(map[string]any)
	if pod["spec"].(map[string]any)["serviceAccountName"] != "os-internal" ||
		framework["StatefulSet/app-service"]["metadata"].(map[string]any)["namespace"] != "os-framework" {
		t.Fatal("the registry caller must match the app-service workload")
	}
}

func TestRegistryIgnoresLegacyGrants(t *testing.T) {
	const chart = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/nonce-mesh.yaml"
	for _, tenant := range []string{"alice", "bob"} {
		ns := "user-space-" + tenant
		values := map[string]any{"bfl": map[string]any{"username": tenant}}
		defaults, err := renderMeshManifestsInNamespace(t, ns, false, values, chart)
		if err != nil {
			t.Fatal(err)
		}
		checkRegistryInstallerIdentity(t, defaults)
		values["bfl"].(map[string]any)["systemServerRegistryHTTPMesh"] = map[string]any{"enforce": true, "grants": []any{
			map[string]any{"operation": "provider-register", "callers": []any{map[string]any{"name": "*", "namespace": "foreign"}}},
		}}
		stale, err := renderMeshManifestsInNamespace(t, ns, false, values, chart)
		if err != nil || !reflect.DeepEqual(stale, defaults) {
			t.Fatalf("stored registry options changed fixed policies for %s: %v", tenant, err)
		}
		if _, err := renderMeshManifestsInNamespace(t, "user-space-other", false, values, chart); err == nil {
			t.Fatal("foreign source namespace accepted")
		}
	}
}
