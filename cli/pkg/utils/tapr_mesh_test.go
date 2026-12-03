package utils

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	apps "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	syaml "sigs.k8s.io/yaml"
)

type policyLookupClient struct{ webhookCAClient }

func (p policyLookupClient) GetClientFor(version, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	resource, _, err := p.webhookCAClient.GetClientFor(version, kind)
	return resource, true, err
}

func TestTAPRChartStagesLinkerdPoliciesBeforeStartingTheOperator(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "tapr", Version: "0.1.0", APIVersion: chart.APIVersionV2}}
	for _, file := range []string{"middleware_deploy.yaml", "sys_event_deploy.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "platform", "tapr", ".olares", "config", "cluster", "deploy", file))
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + file, Data: data})
	}
	for _, phase := range []struct {
		value    string
		replicas string
	}{
		{"", "1"},
		{"prepare", "0"},
		{"enabled", "1"},
	} {
		t.Run(phase.value, func(t *testing.T) {
			vals, err := chartutil.ToRenderValues(c, map[string]interface{}{"rootPath": "/olares", "taprHTTPMesh": "ignored"},
				chartutil.ReleaseOptions{Name: "os-platform", Namespace: "os-platform"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			scheme := runtime.NewScheme()
			if err := corev1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			var inputs []runtime.Object
			policy := ""
			if phase.value != "" {
				inputs = append(inputs, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "os-platform", Name: fm.PlatformRecord}, Data: map[string]string{"phase": phase.value}})
				for _, o := range fm.TAPRObjects() {
					b, err := syaml.Marshal(o.Object)
					if err != nil {
						t.Fatal(err)
					}
					policy += string(b)
				}
			}
			dc := dynamicfake.NewSimpleDynamicClient(scheme, inputs...)
			rendered, err := engine.RenderWithClientProvider(c, vals, policyLookupClient{webhookCAClient{dc}})
			if err != nil {
				t.Fatal(err)
			}
			deploy := rendered["tapr/templates/middleware_deploy.yaml"]
			raw, err := os.ReadFile("../../../framework/app-service/networkpolicy/policies/middleware-native.yaml")
			if err != nil {
				t.Fatal(err)
			}
			assertTAPRBackendIngress(t, string(raw))
			if !strings.Contains(deploy, "replicas: "+phase.replicas) ||
				strings.Contains(deploy, "traffic.olares.io/mtls-mode: Required") != (phase.value != "") {
				t.Fatal("wrong deployment mode")
			}
			if phase.value == "" {
				if strings.TrimSpace(policy) != "" {
					t.Fatal("existing installations implicitly entered the new mesh profile")
				}
				return
			}
			policyChecks := []string{"targetPort: 9080", "value: /middleware/v1/request/info", "name: os-internal", "accessPolicy: deny"}
			for i, check := range policyChecks {
				renderedFile := policy
				if i == 0 {
					renderedFile = deploy
				}
				if !strings.Contains(renderedFile, check) {
					t.Fatalf("TAPR chart lacks %q", check)
				}
			}
			raw, err = os.ReadFile("../../../framework/app-service/networkpolicy/policies/tapr-http.yaml")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(policy, "kind: NetworkPolicy") || !strings.Contains(string(raw), "- port: 4143") || strings.Contains(string(raw), "- port: 9080") {
				t.Fatal("TAPR NetworkPolicy must admit only the inbound proxy port")
			}
		})
	}
}

func assertTAPRBackendIngress(t *testing.T, manifest string) {
	t.Helper()
	sameNamespace := func(app string) netv1.NetworkPolicyPeer {
		return netv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": app}}}
	}
	fromNamespace := func(namespace string, selector metav1.LabelSelector) netv1.NetworkPolicyPeer {
		return netv1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": namespace}},
			PodSelector:       &selector,
		}
	}
	tapr := sameNamespace("tapr-middleware")
	lldap := sameNamespace("lldap")
	citus := map[string]string{"app": "citus", "app.kubernetes.io/name": "citus"}
	coordinator := map[string]string{"app": "citus", "app.kubernetes.io/name": "citus", "statefulset.kubernetes.io/pod-name": "citus-0"}
	kvrocks := map[string]string{"app": "kvrocks", "app.kubernetes.io/name": "kvrocks"}
	nats := map[string]string{"app.kubernetes.io/name": "nats", "app.kubernetes.io/component": "nats", "app.kubernetes.io/instance": "nats"}
	citusApps := fromNamespace("os-framework", metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key: "app", Operator: metav1.LabelSelectorOpIn,
		Values: []string{"appstore", "authelia-backend", "download", "files", "notifications-server", "search3", "search3monitor"},
	}}})
	natsApps := fromNamespace("os-framework", metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key: "app", Operator: metav1.LabelSelectorOpIn,
		Values: []string{"appstore", "authelia-backend", "download", "files", "notifications-server", "search3", "search3monitor", "vault-server"},
	}}})
	natsTiers := fromNamespace("os-framework", metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"app-service", "backup"},
	}}})
	seafile := fromNamespace("os-framework", metav1.LabelSelector{MatchLabels: map[string]string{"tier": "seafile"}})
	vault := fromNamespace("os-framework", metav1.LabelSelector{MatchLabels: map[string]string{"app": "vault-server"}})
	files := fromNamespace("os-framework", metav1.LabelSelector{MatchLabels: map[string]string{"app": "files"}})
	fsnotify := netv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key: "app", Operator: metav1.LabelSelectorOpIn, Values: []string{"jfsnotify-daemon", "jfsnotify-proxy"},
	}}}}
	infisical := fromNamespace("os-protected", metav1.LabelSelector{MatchLabels: map[string]string{"app": "infisical"}})
	systemServer := netv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"bytetrade.io/ns-type": "user-internal"}},
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
			"app": "systemserver", "linkerd.io/control-plane-ns": "os-mesh",
		}},
	}
	want := map[string]struct {
		labels  map[string]string
		callers []netv1.NetworkPolicyPeer
		port    int
	}{
		"olares-platform-tapr-citus-ingress":         {citus, []netv1.NetworkPolicyPeer{tapr}, 5432},
		"olares-platform-tapr-kvrocks-ingress":       {kvrocks, []netv1.NetworkPolicyPeer{tapr}, 6666},
		"olares-platform-tapr-nats-ingress":          {nats, []netv1.NetworkPolicyPeer{tapr}, 4222},
		"olares-platform-builtin-citus-ingress":      {citus, []netv1.NetworkPolicyPeer{citusApps, seafile, infisical, lldap}, 5432},
		"olares-platform-builtin-nats-ingress":       {nats, []netv1.NetworkPolicyPeer{natsApps, seafile, systemServer, natsTiers, lldap}, 4222},
		"olares-platform-builtin-kvrocks-ingress":    {kvrocks, []netv1.NetworkPolicyPeer{infisical, systemServer, files, fsnotify}, 6666},
		"olares-platform-systemserver-citus-ingress": {coordinator, []netv1.NetworkPolicyPeer{systemServer}, 5432},
		"olares-platform-vault-citus-bootstrap-ingress": {
			coordinator, []netv1.NetworkPolicyPeer{vault}, 5432,
		},
		"olares-platform-argo-citus-ingress": {
			coordinator, []netv1.NetworkPolicyPeer{sameNamespace("argo-server"), sameNamespace("workflow-controller")}, 5432,
		},
	}
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	for {
		var policy netv1.NetworkPolicy
		if err := decoder.Decode(&policy); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		expected, exists := want[policy.Name]
		if policy.Kind != "NetworkPolicy" || !exists {
			t.Fatalf("unexpected resource in native dependencies: %s/%s", policy.Kind, policy.Name)
		}
		ports := []netv1.NetworkPolicyPort{{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt(expected.port))}}
		if policy.Namespace != "os-platform" || !reflect.DeepEqual(policy.Spec, netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: expected.labels},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress:     []netv1.NetworkPolicyIngressRule{{From: expected.callers, Ports: ports}},
		}) {
			t.Fatalf("%s has incorrect backend access: %+v", policy.Name, policy.Spec)
		}
		delete(want, policy.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing backend rules: %v", want)
	}
}

func TestReadyTAPRProxyRequiresInjectedNativeSidecar(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Labels: map[string]string{
				"traffic.olares.io/tapr-http-mesh": "required", "linkerd.io/control-plane-ns": "os-mesh",
			},
			Annotations: map[string]string{"config.linkerd.io/default-inbound-policy": "deny"},
		},
	}
	if readyTAPRProxy(pod) {
		t.Fatal("labels and annotations alone must not pass the TAPR rollout")
	}
	pod.Spec.InitContainers = []corev1.Container{
		{Name: "linkerd-init"},
		{Name: "linkerd-proxy", RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways)},
	}
	pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}
	if !readyTAPRProxy(pod) {
		t.Fatal("the enrolled, ready native sidecar should pass")
	}
	pod.Spec.HostNetwork = true
	if readyTAPRProxy(pod) {
		t.Fatal("hostNetwork TAPR must not pass")
	}
}

func TestTAPRRolloutRequiresCurrentReceiverWithoutOutboundIsolation(t *testing.T) {
	ctx := t.Context()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "tapr", Namespace: "os-platform", Labels: map[string]string{"app": "tapr-middleware", "traffic.olares.io/tapr-http-mesh": "required", "linkerd.io/control-plane-ns": "os-mesh"}, Annotations: map[string]string{"config.linkerd.io/default-inbound-policy": "deny"}}, Spec: corev1.PodSpec{InitContainers: []corev1.Container{{Name: "linkerd-init"}, {Name: "linkerd-proxy", RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways)}}}, Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}}}
	deploy := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "tapr-middleware", Namespace: pod.Namespace, Generation: 1}, Spec: apps.DeploymentSpec{Replicas: ptr.To(int32(1)), Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: pod.Labels}}}, Status: apps.DeploymentStatus{ObservedGeneration: 1, ReadyReplicas: 1, UpdatedReplicas: 1, Replicas: 1}}
	kube := fake.NewSimpleClientset(pod, deploy)
	check := func(want bool) {
		t.Helper()
		got, err := taprMeshRolloutReady(ctx, kube)
		if err != nil || got != want {
			t.Fatalf("ready=%t want=%t err=%v", got, want, err)
		}
	}
	check(false)
	p := catalog.TAPRIngress()
	p.Name = catalog.Prefix + p.Name
	policies := kube.NetworkingV1().NetworkPolicies(p.Namespace)
	if _, err := policies.Create(ctx, p, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(true)
	p.Spec.Ingress[0].From = nil
	if _, err := policies.Update(ctx, p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(false)
}
