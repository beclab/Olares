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
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "nonce-contract"}}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + filepath.Base(path), Data: data})
	}
	values, err := chartutil.ToRenderValues(c, map[string]any{"rootPath": "/olares", "autheliaBackendImage": "beclab/auth:0.2.63-1.12.8-50b54e7c", "bfl": map[string]any{"username": tenant}}, release, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := engine.Render(c, values)
	if err != nil {
		t.Fatal(err)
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
					if c["image"] != "beclab/system-server@sha256:b898ad3621187c2d57761f2b26987a6058e619b2e5b5c9c416ea3bcce185cc8d" {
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
			if !reflect.DeepEqual(identity, map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "name": "authelia-backend", "namespace": "os-framework"}}}) {
				t.Fatal("shared or cross-tenant identity can obtain nonce")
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
			docs := renderNonceManifests(t, namespace, tenant,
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

func TestAutheliaUsesDedicatedMeshIdentity(t *testing.T) {
	docs := renderNonceManifests(t, "os-framework", "alice",
		"../../../authelia/.olares/config/cluster/deploy/auth_backend_identity.yaml",
		"../../../authelia/.olares/config/cluster/deploy/auth_backend_deploy.yaml")
	spec := docs["Deployment/authelia-backend"]["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	pod := docs["Deployment/authelia-backend"]["spec"].(map[string]any)["template"].(map[string]any)
	if pod["metadata"].(map[string]any)["annotations"].(map[string]any)["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
		t.Fatal("database init can start before its mesh proxy")
	}
	for _, container := range spec["containers"].([]any) {
		c := container.(map[string]any)
		if c["name"] == "authelia" && c["image"] != "beclab/auth:0.2.63-1.12.8-50b54e7c" {
			t.Fatal("identity migration changed the retained auth image")
		}
	}

	if spec["serviceAccountName"] != "authelia-backend" || spec["serviceAccount"] != "authelia-backend" {
		t.Fatal("Authelia retains shared administrator identity")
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
		{"user-system-alice", "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/nonce-mesh.yaml"},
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
			kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, deploy)}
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
				}, chartutil.ReleaseOptions{Name: "activation", Namespace: file.namespace}, nil)
				if err != nil {
					t.Fatal(err)
				}
				rendered, err := engine.RenderWithClientProvider(ch, values, kube)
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
								Spec struct {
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

func TestStrictSystemServerRegistryHTTPGrants(t *testing.T) {
	const template = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/nonce-mesh.yaml"
	const namespace = "user-space-alice"
	render := func(ns string, enforce, full bool, grants ...map[string]any) (map[string]map[string]any, error) {
		return renderMeshManifestsInNamespace(t, ns, false, map[string]any{
			"fullHTTPMesh": full,
			"bfl": map[string]any{"username": "alice",
				"systemServerRegistryHTTPMesh": map[string]any{"enforce": enforce, "grants": grants}},
		}, template)
	}
	closed, err := render(namespace, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if closed["Server/systemserver-api"]["spec"].(map[string]any)["accessPolicy"] != "deny" ||
		closed["HTTPRoute/systemserver-api-existing"] != nil || closed["AuthorizationPolicy/systemserver-api-existing"] != nil ||
		closed["AuthorizationPolicy/systemserver-nonce"] == nil {
		t.Fatal("empty registry inventory must close the registry while preserving nonce")
	}

	appService := map[string]any{"name": "os-internal", "namespace": "os-framework"}
	provider := map[string]any{"operation": "provider-register", "callers": []any{appService}}
	permission := map[string]any{"operation": "permission-unregister", "callers": []any{
		map[string]any{"name": "installer.example", "namespace": "user-system-alice"},
	}}
	docs, err := render(namespace, true, true, provider, permission)
	if err != nil {
		t.Fatal(err)
	}
	checkExactAuthGrant(t, docs, "systemserver-registry-provider-register", "systemserver-api",
		"POST", "/provider/v2alpha1/register", "os-internal", "os-framework")
	checkExactAuthGrant(t, docs, "systemserver-registry-permission-unregister", "systemserver-api",
		"POST", "/permission/v2alpha1/unregister", "installer.example", "user-system-alice")
	if docs["AuthorizationPolicy/systemserver-registry-provider-unregister"] != nil ||
		docs["AuthorizationPolicy/systemserver-registry-permission-register"] != nil ||
		!reflect.DeepEqual(closed["MeshTLSAuthentication/systemserver-nonce"], docs["MeshTLSAuthentication/systemserver-nonce"]) {
		t.Fatal("a registry grant expanded to another operation or changed the nonce identity")
	}
	for _, grants := range [][]map[string]any{
		{provider, provider},
		{{"operation": "nonce", "callers": []any{appService}}},
		{{"operation": "permission-register"}},
		{{"operation": "permission-register", "callers": []any{appService, appService}}},
		{{"operation": "permission-register", "callers": []any{map[string]any{"name": "*", "namespace": "os-framework"}}}},
		{{"operation": "permission-register", "callers": []any{map[string]any{"name": "installer", "namespace": "*"}}}},
	} {
		if _, err := render(namespace, true, true, grants...); err == nil {
			t.Fatalf("accepted an ambiguous or broad registration grant: %v", grants)
		}
	}
	if _, err := render("user-space-bob", true, true, provider); err == nil {
		t.Fatal("a different namespace could configure the tenant registry")
	}
	if _, err := render(namespace, false, true, provider); err == nil {
		t.Fatal("accepted registration grants without enabling enforcement")
	}
	if _, err := render(namespace, true, false, provider); err == nil {
		t.Fatal("enabled strict registration on the legacy Mesh path")
	}

	rollback, err := render(namespace, false, true)
	if err != nil {
		t.Fatal(err)
	}
	checkRegistryInstallerIdentity(t, rollback)
	if rollback["AuthorizationPolicy/systemserver-registry-provider-register"] != nil ||
		rollback["AuthorizationPolicy/systemserver-registry-permission-unregister"] != nil ||
		!reflect.DeepEqual(rollback["Server/systemserver-api"], docs["Server/systemserver-api"]) ||
		!reflect.DeepEqual(rollback["AuthorizationPolicy/systemserver-nonce"], docs["AuthorizationPolicy/systemserver-nonce"]) {
		t.Fatal("returning to the installer profile must preserve default deny and nonce isolation")
	}
}
