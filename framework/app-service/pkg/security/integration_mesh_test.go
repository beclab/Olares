package security

import (
	"reflect"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

func TestIntegrationAccountMeshManifests(t *testing.T) {
	const integrationChart = "../../../integration/.olares/config/cluster/deploy/"
	resources, err := renderMeshManifests(t, map[string]any{"appServiceAPI": map[string]any{"strict": true}},
		integrationChart+"integration_deploy.yaml", integrationChart+"integration_mesh.yaml",
		"../../../infisical/.olares/config/cluster/deploy/infisical_mesh.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pod := resources["Deployment/integration"]["spec"].(map[string]any)["template"].(map[string]any)
	annotations := pod["metadata"].(map[string]any)["annotations"].(map[string]any)
	spec := pod["spec"].(map[string]any)
	if spec["serviceAccountName"] != "integration" || resources["ServiceAccount/integration"] == nil ||
		annotations["linkerd.io/inject"] != "enabled" || annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" ||
		annotations["traffic.olares.io/mesh-ready"] != "true" || annotations["config.linkerd.io/default-inbound-policy"] != "deny" {
		t.Fatalf("Integration does not roll into its own mesh identity: %v", annotations)
	}
	containers := spec["containers"].([]any)
	if len(containers) != 1 || resources["Service/integration-provider-svc"] != nil || resources["Server/integration-provider"] != nil || resources["HTTPRoute/integration-files-accounts"] != nil {
		t.Fatal("retired Integration provider is still exposed")
	}
	backend := containers[0].(map[string]any)
	if backend["name"] != "integration" || !reflect.DeepEqual(backend["env"], []any{map[string]any{"name": "INFISICAL_URL", "value": "http://infisical-integration-reader.os-protected"}}) {
		t.Fatal("unexpected Integration backend")
	}
	binding := resources["ClusterRoleBinding/backend:os-protected:integration-provider"]
	if !reflect.DeepEqual(binding["subjects"], []any{map[string]any{"kind": "ServiceAccount", "name": "integration", "namespace": "os-protected"}}) ||
		binding["roleRef"].(map[string]any)["name"] != "backend:protected:integration-provider" {
		t.Fatalf("existing TokenReview/SubjectAccessReview role is not scoped to the provider: %v", binding)
	}
	accountBinding := resources["ClusterRoleBinding/backend:os-protected:integration-provider-svc"]
	if !reflect.DeepEqual(accountBinding["subjects"], []any{map[string]any{"kind": "ServiceAccount", "name": "files-server", "namespace": "os-framework"}}) ||
		accountBinding["roleRef"].(map[string]any)["name"] != "backend:integration-provider-svc-account" {
		t.Fatal("Files token review and peer identity must refer to the same account")
	}
	health := resources["HTTPRoute/integration-native-health"]["spec"].(map[string]any)
	probeGrant := resources["AuthorizationPolicy/integration-native-health"]["spec"].(map[string]any)
	if !reflect.DeepEqual(health["rules"], []any{map[string]any{"matches": []any{map[string]any{"method": "GET", "path": map[string]any{"type": "Exact", "value": "/ping"}}}}}) ||
		!reflect.DeepEqual(probeGrant["targetRef"], map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": "integration-native-health"}) ||
		!reflect.DeepEqual(probeGrant["requiredAuthenticationRefs"], []any{}) {
		t.Fatal("unauthenticated probes must be confined to GET /ping")
	}

	for _, tc := range []struct {
		name, server, service, app string
		callers                    []string
		callerNS                   string
		port                       int
		paths                      []string
		hosts                      []any
	}{
		{"integration-native-accounts", "integration-api", "integration-api", "integration", []string{"files-server", "backup-cluster-view"}, "os-framework", 8090, []string{"/native/api/account/list", "/native/api/account/retrieve"}, nil},
		{"integration-native-cookies", "integration-api", "integration-api", "integration", []string{"download-cluster-view"}, "os-framework", 8090, []string{"/native/api/cookie/retrieve"}, nil},
		{"infisical-integration-secrets", "infisical-vault", "infisical-integration-reader", "infisical", []string{"integration"}, "os-protected", 8080, []string{"/ListSecret", "/RetrieveSecret"}, []any{"infisical-integration-reader.os-protected"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := resources["Service/"+tc.service]["spec"].(map[string]any)
			server := resources["Server/"+tc.server]["spec"].(map[string]any)
			port := service["ports"].([]any)[0].(map[string]any)
			selector := map[string]any{"app": tc.app}
			if tc.service == "integration-api" {
				selector[platformMeshControlPlaneLabel] = MeshControlPlaneNamespace
				selector["traffic.olares.io/platform-mesh"] = "true"
			}
			if service["type"] != "ClusterIP" || port["port"] != tc.port || port["targetPort"] != tc.port || port["appProtocol"] != "http" ||
				server["port"] != tc.port || server["accessPolicy"] != "deny" || server["proxyProtocol"] != "HTTP/1" ||
				!reflect.DeepEqual(service["selector"], selector) ||
				!reflect.DeepEqual(server["podSelector"], map[string]any{"matchLabels": map[string]any{"app": tc.app}}) {
				t.Fatalf("Service and deny-by-default Linkerd Server do not match: %v / %v", service, server)
			}
			route := resources["HTTPRoute/"+tc.name]["spec"].(map[string]any)
			matches := []any{}
			for _, path := range tc.paths {
				matches = append(matches, map[string]any{"method": "POST", "path": map[string]any{"type": "Exact", "value": path}})
			}
			if !reflect.DeepEqual(route["rules"], []any{map[string]any{"matches": matches}}) ||
				(tc.hosts != nil && !reflect.DeepEqual(route["hostnames"], tc.hosts)) || (tc.hosts == nil && route["hostnames"] != nil) ||
				!reflect.DeepEqual(route["parentRefs"], []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": tc.server}}) {
				t.Fatalf("unexpected HTTP use of provider endpoint: %v", route)
			}
			authn := resources["MeshTLSAuthentication/"+tc.name]["spec"].(map[string]any)
			authz := resources["AuthorizationPolicy/"+tc.name]["spec"].(map[string]any)
			var identities []any
			for _, sa := range tc.callers {
				identities = append(identities, map[string]any{"kind": "ServiceAccount", "name": sa, "namespace": tc.callerNS})
			}
			if !reflect.DeepEqual(authn["identityRefs"], identities) ||
				!reflect.DeepEqual(authz["targetRef"], map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": tc.name}) ||
				!reflect.DeepEqual(authz["requiredAuthenticationRefs"], []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": tc.name}}) {
				t.Fatalf("unexpected service-account grant: %v / %v", authn, authz)
			}
		})
	}
}

func TestIntegrationAccountMeshOnlyGrantsVerifiedServiceEndpoints(t *testing.T) {
	for _, tc := range []struct {
		flow, sourceNS, sourceApp, service, targetApp string
		port                                          int32
	}{
		{"files-integration-api", "os-framework", "files", "integration-api", "integration", 8090},
		{"backup-integration-api", "os-framework", "backup", "integration-api", "integration", 8090},
		{"download-integration-api", "os-framework", "download", "integration-api", "integration", 8090},
		{"integration-infisical", "os-protected", "integration", "infisical-integration-reader", "infisical", 8080},
	} {
		t.Run(tc.flow, func(t *testing.T) {
			key := types.NamespacedName{Namespace: "os-protected", Name: tc.service}
			if !slices.Contains(PlatformTrafficServices(tc.sourceNS), key) || !slices.Contains(PlatformTrafficServices(key.Namespace), key) ||
				!slices.Contains(PlatformTrafficNamespaces(key), tc.sourceNS) || !slices.Contains(PlatformTrafficNamespaces(key), key.Namespace) {
				t.Fatal("Service changes must requeue both the source and target policies")
			}
			source := map[string]string{"app": tc.sourceApp, platformMeshControlPlaneLabel: MeshControlPlaneNamespace, "traffic.olares.io/platform-mesh": "true"}
			if tc.sourceApp == "backup" {
				delete(source, "app")
				source["tier"] = "backup"
			}
			target := map[string]string{"app": tc.targetApp, platformMeshControlPlaneLabel: MeshControlPlaneNamespace, "traffic.olares.io/platform-mesh": "true"}
			for _, mode := range []string{"ready", "deleted", "wrong-port", "wrong-pods", "wrong-protocol", "headless"} {
				t.Run(mode, func(t *testing.T) {
					service := &corev1.Service{
						ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
						Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.96.0.70", Selector: map[string]string{"app": tc.targetApp},
							Ports: []corev1.ServicePort{{Port: tc.port, TargetPort: intstr.FromInt32(tc.port), Protocol: corev1.ProtocolTCP, AppProtocol: ptr.To("http")}}},
					}
					if key == integrationAPIService {
						service.Spec.Selector = map[string]string{"app": tc.targetApp, platformMeshControlPlaneLabel: MeshControlPlaneNamespace, "traffic.olares.io/platform-mesh": "true"}
					}
					switch mode {
					case "deleted":
						service = nil
					case "wrong-port":
						service.Spec.Ports[0].TargetPort = intstr.FromInt32(tc.port + 1)
					case "wrong-pods":
						service.Spec.Selector["app"] = "unrelated"
					case "wrong-protocol":
						service.Spec.Ports[0].AppProtocol = ptr.To("linkerd.io/opaque")
					case "headless":
						service.Spec.ClusterIP = corev1.ClusterIPNone
					}
					services := map[types.NamespacedName]*corev1.Service{key: service}
					policy := func(namespace, direction string) netv1.NetworkPolicy {
						for _, p := range BuildPlatformTrafficPolicies(namespace, services) {
							if p.Name == "olares-platform-"+tc.flow+"-"+direction {
								return p
							}
						}
						t.Fatalf("missing controller-owned %s policy", direction)
						return netv1.NetworkPolicy{}
					}
					in, out := policy(key.Namespace, "ingress"), policy(tc.sourceNS, "egress")
					RestrictPlatformHTTPIngress(&in)
					if mode != "ready" {
						if len(in.Spec.Ingress)+len(out.Spec.Egress) != 0 {
							t.Fatalf("Service drift retained access: %v / %v", in.Spec, out.Spec)
						}
						return
					}
					wantIn := []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{platformPeer(tc.sourceNS, source)}, Ports: []netv1.NetworkPolicyPort{tcpPort(4143)}}}
					wantOut := []netv1.NetworkPolicyEgressRule{{To: []netv1.NetworkPolicyPeer{platformPeer(key.Namespace, target)}, Ports: []netv1.NetworkPolicyPort{tcpPort(4143)}}}
					if !IsTrafficGroupManagedNP(&in) || !IsTrafficGroupManagedNP(&out) || !reflect.DeepEqual(in.Spec.PodSelector.MatchLabels, target) ||
						!reflect.DeepEqual(out.Spec.PodSelector.MatchLabels, source) || !reflect.DeepEqual(in.Spec.Ingress, wantIn) || !reflect.DeepEqual(out.Spec.Egress, wantOut) {
						t.Fatalf("expected only these meshed endpoints and port: %v / %v", in.Spec, out.Spec)
					}
				})
			}
		})
	}
}
