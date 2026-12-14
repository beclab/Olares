package utils

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	apps "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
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
		require.NoError(t, err)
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
			require.NoError(t, err)
			scheme := runtime.NewScheme()
			require.NoError(t, corev1.AddToScheme(scheme))
			var inputs []runtime.Object
			policy := ""
			if phase.value != "" {
				inputs = append(inputs, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "os-platform", Name: fm.PlatformRecord}, Data: map[string]string{"phase": phase.value}})
				for _, o := range fm.TAPRObjects(false) {
					b, err := syaml.Marshal(o.Object)
					require.NoError(t, err)
					policy += string(b)
				}
			}
			dc := dynamicfake.NewSimpleDynamicClient(scheme, inputs...)
			rendered, err := engine.RenderWithClientProvider(c, vals, policyLookupClient{webhookCAClient{dc}})
			require.NoError(t, err)
			deploy := rendered["tapr/templates/middleware_deploy.yaml"]
			raw := []byte(rules.IngressManifest("middleware-native"))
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
			policyChecks := []string{"targetPort: 9080", "value: /middleware/v1/request/info", "name: app-service-runtime", "accessPolicy: deny"}
			for i, check := range policyChecks {
				renderedFile := policy
				if i == 0 {
					renderedFile = deploy
				}
				if !strings.Contains(renderedFile, check) {
					t.Fatalf("TAPR chart lacks %q", check)
				}
			}
			raw = []byte(rules.IngressManifest("tapr-http"))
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
	citus := map[string]string{"app": "citus", "app.kubernetes.io/name": "citus"}
	coordinator := map[string]string{"app": "citus", "app.kubernetes.io/name": "citus", "statefulset.kubernetes.io/pod-name": "citus-0"}
	kvrocks := map[string]string{"app": "kvrocks", "app.kubernetes.io/name": "kvrocks"}
	nats := map[string]string{"app.kubernetes.io/name": "nats", "app.kubernetes.io/component": "nats", "app.kubernetes.io/instance": "nats"}
	frameworkApps := fromNamespace("os-framework", metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key: "app", Operator: metav1.LabelSelectorOpIn,
		Values: []string{"appstore", "download", "files", "notifications-server", "search3", "search3monitor"},
	}}})
	seafile := fromNamespace("os-framework", metav1.LabelSelector{MatchLabels: map[string]string{"tier": "seafile"}})
	vault := fromNamespace("os-framework", metav1.LabelSelector{MatchLabels: map[string]string{"app": "vault-server"}})
	systemServer := netv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"bytetrade.io/ns-type": "user-internal"}},
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
			"app": "systemserver", "linkerd.io/control-plane-ns": "os-mesh",
		}},
	}
	frontend := netv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"bytetrade.io/ns-type": "user-space"}},
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
			"app": "olares-app", "linkerd.io/control-plane-ns": "os-mesh", "traffic.olares.io/platform-mesh": "true",
		}},
	}
	want := map[string]struct {
		labels  map[string]string
		callers []netv1.NetworkPolicyPeer
		port    int
	}{
		"allow-citus-tcp-5432":   {citus, []netv1.NetworkPolicyPeer{frameworkApps, seafile, tapr}, 5432},
		"allow-nats-tcp-4222":    {nats, []netv1.NetworkPolicyPeer{frontend, frameworkApps, seafile, systemServer, tapr}, 4222},
		"allow-kvrocks-tcp-6666": {kvrocks, []netv1.NetworkPolicyPeer{frontend, systemServer, tapr}, 6666},
		"allow-citus-coordinator-tcp-5432": {coordinator, []netv1.NetworkPolicyPeer{
			frontend, systemServer, vault, sameNamespace("argo-server"), sameNamespace("workflow-controller"),
		}, 5432},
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
	pod.Spec.ServiceAccountName = "middleware-operator"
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
	pod.Spec.ServiceAccountName = "middleware-operator"
	deploy.Spec.Template.Spec.ServiceAccountName = "middleware-operator"
	kube := fake.NewSimpleClientset(pod, deploy)
	check := func(want bool) {
		t.Helper()
		got, err := taprWorkloadsReady(ctx, kube)
		if got && err == nil {
			got, err = observation.TAPRReceiver(ctx, kube, false)
		}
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
	check(false)
	projected := catalog.ProtectedIngress("tapr-http", p.Namespace, rules.ProtectedCalls("tapr-http"))
	projected.Name = catalog.Prefix + projected.Name
	if _, err := policies.Create(ctx, projected, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(true)
	pod.Spec.ServiceAccountName = "os-internal"
	_, err := kube.CoreV1().Pods(pod.Namespace).Update(ctx, pod, metav1.UpdateOptions{})
	require.NoError(t, err)
	check(false)
	pod.Spec.ServiceAccountName = "middleware-operator"
	_, err = kube.CoreV1().Pods(pod.Namespace).Update(ctx, pod, metav1.UpdateOptions{})
	require.NoError(t, err)
	check(true)
	deploy.Spec.Template.Spec.ServiceAccountName = "os-internal"
	_, err = kube.AppsV1().Deployments(deploy.Namespace).Update(ctx, deploy, metav1.UpdateOptions{})
	require.NoError(t, err)
	ready, err := taprWorkloadsReady(ctx, kube)
	require.Error(t, err)
	require.False(t, ready)
	deploy.Spec.Template.Spec.ServiceAccountName = "middleware-operator"
	_, err = kube.AppsV1().Deployments(deploy.Namespace).Update(ctx, deploy, metav1.UpdateOptions{})
	require.NoError(t, err)
	check(true)
	if got, err := observation.TAPRReceiver(ctx, kube, true); err != nil || got {
		t.Fatalf("retired mode accepted the old proxy peer: %v, %v", got, err)
	}
	catalog.WithdrawTenantProxy(p)
	if _, err := policies.Update(ctx, p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, err := observation.TAPRReceiver(ctx, kube, true); err != nil || !got {
		t.Fatalf("cold install must accept the reduced ingress: %v, %v", got, err)
	}
	check(false)
	p.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{}}
	if _, err := policies.Update(ctx, p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestTAPRReadinessUsesInstalledProxyMode(t *testing.T) {
	kube := fake.NewSimpleClientset()
	ctx := t.Context()
	retired, err := tenantProxyRetired(ctx, kube)
	if err != nil || retired || len(observation.TAPRRoutes(retired)) != 2 {
		t.Fatal("legacy readiness contract changed", err)
	}
	controller := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: catalog.Owner, Namespace: "kube-system"}}
	controller.Spec.Template.Annotations = map[string]string{catalog.TenantProxyAnnotation: "retired"}
	if _, err := kube.AppsV1().Deployments("kube-system").Create(ctx, controller, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	retired, err = tenantProxyRetired(ctx, kube)
	routes := observation.TAPRRoutes(retired)
	if err != nil || !retired || len(routes) != 1 || routes[0].Name != "tapr-request-info" {
		t.Fatal("fresh installation should wait for the installer route only", routes, err)
	}
}

// Exercise the CLI's actual clients before the TAPR or Linkerd CRDs exist.
func TestFreshPlatformPreparesBeforeTheMiddlewareWorkload(t *testing.T) {
	assets := os.Getenv("OLARES_NP_ENVTEST_ASSETS")
	if assets == "" {
		t.Skip("set OLARES_NP_ENVTEST_ASSETS to run the isolated Kubernetes control plane")
	}
	file, err := os.Open("../bootstrap/trafficpolicy/olares-traffic-policy-controller.yaml")
	require.NoError(t, err)
	defer file.Close()
	var crd ext.CustomResourceDefinition
	require.NoError(t, yaml.NewYAMLOrJSONDecoder(file, 4096).Decode(&crd))
	env := &envtest.Environment{BinaryAssetsDirectory: assets, CRDs: []*ext.CustomResourceDefinition{&crd}}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	kube, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	dc, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	_, err = kube.CoreV1().ConfigMaps("kube-system").Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: catalog.Owner, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}, Annotations: map[string]string{"traffic.olares.io/platform-bootstrap": "pending"}}}, metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = platform.Open(ctx, kube, dc)
	require.NoError(t, err)
	if _, err := kube.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-platform"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ctrl := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: catalog.Owner}, Spec: apps.DeploymentSpec{
		Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": catalog.Owner}},
		Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": catalog.Owner}, Annotations: map[string]string{catalog.TenantProxyAnnotation: "retired"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "controller", Image: "fixture.invalid/controller"}}}},
	}}
	if _, err := kube.AppsV1().Deployments(ctrl.Namespace).Create(ctx, ctrl, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	releases := &action.Configuration{Releases: storage.Init(driver.NewMemory())}
	for i := 0; i < 2; i++ {
		if ready, err := PreparePlatformController(ctx, cfg, releases, false); err != nil || !ready {
			t.Fatal("cannot stage middleware on a cold install", ready, err)
		}
		cm, err := readInventory(ctx, kube, "os-platform", fm.PlatformRecord)
		if err != nil || cm == nil || cm.Data["phase"] != "prepare" {
			t.Fatal("unexpected enrollment", cm, err)
		}
	}
	if err := WaitForTAPRMesh(ctx, cfg); err == nil || !strings.Contains(err.Error(), "tapr-middleware") {
		t.Fatal("accepted a missing middleware deployment", err)
	}
}
