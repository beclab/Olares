package security

import (
	"os"
	"reflect"
	"testing"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"
)

func TestTenantBootstrapWorkloadsCanReachMeshIdentity(t *testing.T) {
	raw, err := os.ReadFile("../../../../build/base-package/wizard/config/network-bootstrap/templates/linkerd-identity.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var policy netv1.NetworkPolicy
	if err := yaml.Unmarshal(raw, &policy); err != nil {
		t.Fatal(err)
	}

	canReachIdentity := func(namespace, pod labels.Set) bool {
		t.Helper()
		for _, rule := range policy.Spec.Ingress {
			for _, port := range rule.Ports {
				if port.Port == nil || port.Port.IntValue() != 8080 {
					continue
				}
				for _, from := range rule.From {
					ns, err := metav1.LabelSelectorAsSelector(from.NamespaceSelector)
					if err != nil {
						t.Fatal(err)
					}
					workload, err := metav1.LabelSelectorAsSelector(from.PodSelector)
					if err != nil {
						t.Fatal(err)
					}
					if ns.Matches(namespace) && (from.PodSelector == nil || workload.Matches(pod)) {
						return true
					}
				}
			}
		}
		return false
	}

	for _, tenant := range []string{"alice", "bob"} {
		t.Run(tenant, func(t *testing.T) {
			namespace := "user-space-" + tenant
			docs, err := renderMeshManifestsInNamespace(t, namespace, true, map[string]any{
				"bfl":       map[string]any{"username": tenant},
				"userspace": map[string]any{"appCache": "/cache", "appData": "/app", "userData": "/user"},
			}, "../../../../apps/.olares/config/user/helm-charts/wizard/templates/wizard_deploy.yaml",
				"../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml",
				"../../../authelia/.olares/config/user/helm-charts/auth/templates/auth_deploy.yaml")
			if err != nil {
				t.Fatal(err)
			}
			nsLabels := labels.Set{"kubernetes.io/metadata.name": namespace, NamespaceTypeLabel: UserSpace}
			for _, name := range []string{"wizard", "authelia-deployment", "olares-app-deployment"} {
				template := docs["Deployment/"+name]["spec"].(map[string]any)["template"].(map[string]any)
				metadata := template["metadata"].(map[string]any)
				podLabels := labels.Set{}
				for k, v := range metadata["labels"].(map[string]any) {
					podLabels[k] = v.(string)
				}
				annotations := metadata["annotations"].(map[string]any)
				if annotations["linkerd.io/inject"] != "enabled" || annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" ||
					!canReachIdentity(nsLabels, podLabels) {
					t.Fatalf("%s cannot bootstrap its Linkerd proxy", name)
				}
				delete(podLabels, "traffic.olares.io/platform-mesh")
				if canReachIdentity(nsLabels, podLabels) {
					t.Fatalf("%s unexpectedly reaches the identity service without enrollment", name)
				}
				if name == "wizard" {
					containers := template["spec"].(map[string]any)["containers"].([]any)
					probe := containers[0].(map[string]any)["readinessProbe"].(map[string]any)["httpGet"].(map[string]any)
					if probe["port"] != 80 || probe["path"] != "/" {
						t.Fatalf("Wizard readiness does not exercise the web server: %v", probe)
					}
				}
			}
		})
	}
}

func TestTenantTaprImagesCanReachOnlyLinkerdProxyControlPorts(t *testing.T) {
	policies := LinkerdBootstrapIngressPolicies()

	const injected = "linkerd.io/control-plane-ns"
	for _, tc := range []struct {
		name, namespaceType, app, controlPlane string
		ports                                  []int
	}{
		{"injected tenant TAPR", Internal, "tapr-images", "os-mesh", []int{8080, 8086, 8090}},
		{"uninjected tenant TAPR", Internal, "tapr-images", "", nil},
		{"other control plane", Internal, "tapr-images", "other-mesh", nil},
		{"unenrolled tenant workload", Internal, "other-app", "", nil},
		{"unenrolled outside tenant system namespace", UserSpace, "tapr-images", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ports []int
			for _, policy := range policies {
				for _, rule := range policy.Spec.Ingress {
					for _, peer := range rule.From {
						ns, err := metav1.LabelSelectorAsSelector(peer.NamespaceSelector)
						if err != nil {
							t.Fatal(err)
						}
						pod, err := metav1.LabelSelectorAsSelector(peer.PodSelector)
						if err != nil {
							t.Fatal(err)
						}
						if !ns.Matches(labels.Set{NamespaceTypeLabel: tc.namespaceType}) ||
							(peer.PodSelector != nil && !pod.Matches(labels.Set{"app": tc.app, injected: tc.controlPlane})) {
							continue
						}
						if len(rule.Ports) == 0 {
							t.Fatal("matched a grant with unrestricted ports")
						}
						for _, port := range rule.Ports {
							if port.Port == nil || port.EndPort != nil || port.Protocol == nil || *port.Protocol != "TCP" {
								t.Fatalf("unexpected control-plane port: %+v", port)
							}
							ports = append(ports, port.Port.IntValue())
						}
						break
					}
				}
			}
			if !reflect.DeepEqual(ports, tc.ports) {
				t.Fatalf("allowed ports = %v, want %v", ports, tc.ports)
			}
		})
	}
}
