package utils

import (
	"os"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestInstallControllerBeforeCNI(t *testing.T) {
	const file = "../../../build/base-package/wizard/config/network-policy-controller.yaml"
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	apply := func() error {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		return applyNetworkController(t.Context(), dc, f)
	}
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	gvr := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	client := dc.Resource(gvr).Namespace("kube-system")
	dep, err := client.Get(t.Context(), controllerName, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sa, _, _ := unstructured.NestedString(dep.Object, "spec", "template", "spec", "serviceAccountName")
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
	data, err := os.ReadFile("../../../build/base-package/wizard/config/network-policy-controller.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	docs := strings.Split(string(data), "\n---\n")
	if err := applyNetworkController(ctx, dc, strings.NewReader(strings.Join(docs[:2], "\n---\n"))); err == nil {
		t.Fatal("accepted incomplete bootstrap")
	}
	apply := func() error { return applyNetworkController(ctx, dc, strings.NewReader(string(data))) }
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
}
