package trafficpolicy

import (
	"context"
	"errors"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/cli/pkg/utils"
	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestInstallControllerBeforeCNI(t *testing.T) {
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	if err := applyNetworkController(t.Context(), dc, strings.NewReader(trafficControllerManifest)); err != nil {
		t.Fatal(err)
	}
	gvr := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	client := dc.Resource(gvr).Namespace("kube-system")
	dep, err := client.Get(t.Context(), controllerName, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sa, _, _ := unstructured.NestedString(dep.Object, "spec", "template", "spec", "serviceAccountName")
	raw, _, _ := unstructured.NestedString(dep.Object, "spec", "template", "metadata", "annotations", "access.olares.io/system-rule-catalog")
	catalogConfig, err := systemrules.Decode(raw)
	if err != nil || len(catalogConfig.Routes) != 3 {
		t.Fatalf("missing offline activation catalog: %v", err)
	}
	if sa != controllerName || dep.GetLabels()[catalog.OwnerLabel] != controllerName {
		t.Fatal("deployment did not use the dedicated identity")
	}
}

func TestNetworkControllerGateRequiresLiveIsolation(t *testing.T) {
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-alice"}}
	dep := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: controllerName, Namespace: "kube-system", Generation: 2}, Status: apps.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}}
	deny := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "olares-namespace-default-deny-ingress", Namespace: ns.Name, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	kube := fake.NewSimpleClientset(ns, dep, deny)
	check := func(want bool) {
		t.Helper()
		pending, err := pendingNetworkController(t.Context(), kube)
		ready := pending == ""
		if err != nil || ready != want {
			t.Fatalf("ready=%t want %t err=%v", ready, want, err)
		}
	}
	check(false)
	dep.Status.ObservedGeneration = 2
	if _, err := kube.AppsV1().Deployments(dep.Namespace).UpdateStatus(t.Context(), dep, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(false)
	policies := kube.NetworkingV1().NetworkPolicies(ns.Name)
	for _, p := range catalog.InternalIngress(ns) {
		p.Name = catalog.Prefix + p.Name
		if _, err := policies.Create(t.Context(), &p, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	for _, old := range []netv1.NetworkPolicy{
		{ObjectMeta: meta.ObjectMeta{Name: "legacy-egress", Namespace: ns.Name, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress}}},
		{ObjectMeta: meta.ObjectMeta{Name: "legacy-route", Namespace: ns.Name, Labels: map[string]string{catalog.OwnerLabel: "app-service", "gateway.olares.io/transport-route": "old"}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}},
	} {
		if _, err := policies.Create(t.Context(), &old, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		check(false)
		if err := policies.Delete(t.Context(), old.Name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		check(true)
	}
	deny.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{}}
	if _, err := policies.Update(t.Context(), deny, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestNetworkControllerGateWaitsForGPUDefaultRemoval(t *testing.T) {
	ctx := t.Context()
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-gpu"}}
	dep := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: controllerName, Namespace: "kube-system", Generation: 1}, Status: apps.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}}
	kube := fake.NewSimpleClientset(ns, dep)
	policies := kube.NetworkingV1().NetworkPolicies(ns.Name)
	check := func(want string) {
		t.Helper()
		if pending, err := pendingNetworkController(ctx, kube); err != nil || pending != want {
			t.Fatalf("pending=%q, want %q: %v", pending, want, err)
		}
	}
	check("")
	for _, name := range []string{"olares-namespace-default-deny-ingress", "transport-internal-udp", "transport-internal-mesh"} {
		old := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns.Name, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
		if _, err := policies.Create(ctx, old, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		check("os-gpu/" + name + " to retire")
		if err := policies.Delete(ctx, name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		check("")
	}
	other := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-gpu-test"}}
	if _, err := kube.CoreV1().Namespaces().Create(ctx, other, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	check("os-gpu-test/olares-namespace-default-deny-ingress")
}

func TestBootstrapManifestRetryOnAPIServer(t *testing.T) {
	assets := os.Getenv("OLARES_NP_ENVTEST_ASSETS")
	if assets == "" {
		t.Skip("set OLARES_NP_ENVTEST_ASSETS to Kubernetes 1.33 envtest binaries")
	}
	fixture := &envtest.Environment{BinaryAssetsDirectory: assets}
	cfg, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := fixture.Stop(); err != nil {
			t.Error(err)
		}
	})
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	docs := strings.Split(trafficControllerManifest, "\n---\n")
	if err := applyNetworkController(ctx, dc, strings.NewReader(strings.Join(docs[:2], "\n---\n"))); err == nil {
		t.Fatal("accepted incomplete bootstrap")
	}
	dir := writePinnedFixture(t)
	apply := func() error { return Install(ctx, cfg, dir) }
	bindings := dc.Resource(schema.GroupVersionResource{Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicybindings"})
	old := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicyBinding",
		"metadata": map[string]any{"name": "olares-network-policy"},
		"spec":     map[string]any{"policyName": "olares-network-policy", "validationActions": []any{"Deny"}},
	}}
	if _, err := bindings.Create(ctx, old, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err == nil || !strings.Contains(err.Error(), "existing network-policy writer") {
		t.Fatalf("overlapping writers accepted: %v", err)
	}
	if err := bindings.Delete(ctx, old.GetName(), meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err != nil {
		t.Fatalf("resume interrupted bootstrap: %v", err)
	}
	kube := dc.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}).Namespace("kube-system")
	original, err := kube.Get(ctx, controllerName, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	t.Run("resume waits for the controller replica", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		if err := Ensure(ctx, cfg, dir); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "current controller replica") {
			t.Fatalf("resume before the controller is ready: %v", err)
		}
	})
	live, err := kube.Get(ctx, controllerName, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if original.GetUID() != live.GetUID() || original.GetGeneration() != live.GetGeneration() {
		t.Fatal("retry restarted a healthy controller")
	}
	live.SetLabels(map[string]string{catalog.OwnerLabel: "another-installer"})
	if _, err := kube.Update(ctx, live, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err == nil || !strings.Contains(err.Error(), "unexpected owner of Deployment") {
		t.Fatalf("foreign controller: %v", err)
	}
	t.Run("wizard installer", func(t *testing.T) { testFirstWizardInstallerOnAPIServer(t, cfg) })
}

func TestNetworkControllerGateChecksCurrentMiddlewarePermissions(t *testing.T) {
	ctx := t.Context()
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-platform"}}
	dep := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: controllerName, Namespace: "kube-system", Generation: 1}, Status: apps.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}}
	deny := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "olares-namespace-default-deny-ingress", Namespace: ns.Name, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	kube := fake.NewSimpleClientset(ns, dep, deny)
	policies := kube.NetworkingV1().NetworkPolicies(ns.Name)
	services := kube.CoreV1().Services(ns.Name)
	read := func(name string) (*core.Service, error) { return services.Get(ctx, name, meta.GetOptions{}) }
	publish := func(p netv1.NetworkPolicy) {
		t.Helper()
		p.Name = catalog.Prefix + p.Name
		live, err := policies.Get(ctx, p.Name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = policies.Create(ctx, &p, meta.CreateOptions{})
		} else if err == nil {
			p.ResourceVersion = live.ResourceVersion
			_, err = policies.Update(ctx, &p, meta.UpdateOptions{})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	syncMiddleware := func() {
		t.Helper()
		list, err := catalog.MiddlewareIngress(ns.Name, read)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			publish(p)
		}
	}
	check := func(want string) {
		t.Helper()
		pending, err := pendingNetworkController(ctx, kube)
		if err != nil || pending != want {
			t.Fatalf("pending %q, want %q: %v", pending, want, err)
		}
	}
	for _, p := range append(catalog.Static(ns.Name), catalog.InternalIngress(ns)...) {
		publish(p)
	}
	syncMiddleware()
	check("")
	kv := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "redis-cluster-proxy", Namespace: ns.Name}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": "kvrocks", "app.kubernetes.io/name": "kvrocks"}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: 6379, TargetPort: intstr.FromInt32(6666)}}}}
	if _, err := services.Create(ctx, kv, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	const pending = "os-platform/transport-allow-kvrocks-tcp-6666 to converge"
	check(pending)
	syncMiddleware()
	check("")
	if err := services.Delete(ctx, kv.Name, meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	check(pending)
	syncMiddleware()
	legacy := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "olares-platform-files-kvrocks-ingress", Namespace: ns.Name, Labels: map[string]string{catalog.OwnerLabel: "app-service", "app.kubernetes.io/name": "traffic-group"}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	if _, err := policies.Create(ctx, legacy, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	check("os-platform/" + legacy.Name + " to retire")
	if err := policies.Delete(ctx, legacy.Name, meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	check("")
}

func testFirstWizardInstallerOnAPIServer(t *testing.T, cfg *rest.Config) {
	t.Helper()
	ctx := t.Context()
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"user-space-first", "user-space-member"} {
		if _, err := kube.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}}, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := utils.EnrollFirstWizard(ctx, cfg, "user-space-first"); err != nil {
		t.Fatal(err)
	}
	if err := utils.EnrollFirstWizard(ctx, cfg, "user-space-member"); err == nil {
		t.Fatal("tenant acquired an existing installer enrollment")
	}
	if err := utils.WaitForFirstWizard(ctx, cfg, "user-space-member"); err == nil {
		t.Fatal("readiness accepted another namespace")
	}
	// Expire between one-second polls while the Wizard Service is still absent.
	deadline, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if err := utils.WaitForFirstWizard(deadline, cfg, "user-space-first"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("readiness before Helm creates the Service: %v", err)
	}
}

func writePinnedFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "wizard", "config")
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	manifest := sourceImageLine.ReplaceAllString(trafficControllerManifest, "          image: beclab/app-service@sha256:"+strings.Repeat("a", 64))
	if err := os.WriteFile(filepath.Join(target, "network-policy-controller.yaml"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}
func TestReleaseDigestCannotChangeBootstrapAuthority(t *testing.T) {
	dir := writePinnedFixture(t)
	manifest, err := pinnedManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(manifest, "  failurePolicy: Fail", "  failurePolicy: Ignore", 1)
	if modified == manifest {
		t.Fatal("missing admission guard")
	}
	if err = os.WriteFile(filepath.Join(dir, "wizard", "config", "network-policy-controller.yaml"), []byte(modified), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = pinnedManifest(dir); err == nil {
		t.Fatal("accepted altered admission policy")
	}
}
