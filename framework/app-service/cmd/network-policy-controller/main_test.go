package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	kubeconfig "k8s.io/client-go/tools/clientcmd/api"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// The fixture has no Olares or Linkerd CRDs, scheduler, CNI or existing
// kubeconfig. Real API admission and RBAC apply to each reconciliation.
func TestStandaloneColdStartUpgradeAndRestart(t *testing.T) {
	if os.Getenv("OLARES_TEST_NP_CHILD") == "1" {
		cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
		if err != nil {
			t.Fatal(err)
		}
		if err := run(ctrl.SetupSignalHandler(), cfg, "0"); err != nil {
			t.Fatal(err)
		}
		return
	}
	assets := os.Getenv("OLARES_NP_ENVTEST_ASSETS")
	if assets == "" {
		t.Skip("set OLARES_NP_ENVTEST_ASSETS to Kubernetes 1.33 envtest binaries")
	}
	testEnv := &envtest.Environment{BinaryAssetsDirectory: assets}
	cfg, err := testEnv.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := testEnv.Stop(); err != nil {
			t.Error(err)
		}
	})
	admin, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx, finish := context.WithTimeout(t.Context(), 70*time.Second)
	defer finish()
	file, err := os.Open("../../../../build/base-package/wizard/config/network-policy-controller.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := yaml.NewYAMLOrJSONDecoder(file, 4096)
	for {
		obj := &unstructured.Unstructured{}
		err := decoder.Decode(obj)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := admin.Create(ctx, obj); err != nil {
			t.Fatalf("bootstrap %s: %v", obj.GetKind(), err)
		}
	}
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-alice"}}
	if err := admin.Create(ctx, ns); err != nil {
		t.Fatal(err)
	}
	legacy := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "app-np"}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}, Ingress: []netv1.NetworkPolicyIngressRule{{}}}}
	if err := admin.Create(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	controller := rest.CopyConfig(cfg)
	controller.Impersonate.UserName = "system:serviceaccount:kube-system:olares-network-policy"
	restricted, err := client.New(controller, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := restricted.List(ctx, &core.SecretList{}); !apierrors.IsForbidden(err) {
		t.Fatalf("controller can read secrets: %v", err)
	}
	if err := restricted.Create(ctx, &rbac.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "rbac-probe"}}); !apierrors.IsForbidden(err) {
		t.Fatalf("controller can change RBAC: %v", err)
	}
	kc := kubeconfig.NewConfig()
	kc.Clusters["fixture"] = &kubeconfig.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	kc.AuthInfos["controller"] = &kubeconfig.AuthInfo{ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData, Impersonate: controller.Impersonate.UserName}
	kc.Contexts["fixture"] = &kubeconfig.Context{Cluster: "fixture", AuthInfo: "controller"}
	kc.CurrentContext = "fixture"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*kc, path); err != nil {
		t.Fatal(err)
	}
	start := func() func() {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStandaloneColdStartUpgradeAndRestart$")
		cmd.Env = append(os.Environ(), "OLARES_TEST_NP_CHILD=1", "KUBECONFIG="+path)
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		return func() {
			_ = cmd.Process.Signal(os.Interrupt)
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("controller exit: %v: %s", err, output.String())
				}
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				<-done
				t.Error("controller did not stop")
			}
		}
	}
	denyKey := client.ObjectKey{Namespace: ns.Name, Name: "olares-namespace-default-deny-ingress"}
	verify := func() {
		t.Helper()
		err := wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
			var p netv1.NetworkPolicy
			if err := admin.Get(ctx, denyKey, &p); err != nil {
				return false, client.IgnoreNotFound(err)
			}
			if !catalog.IsDeny(&p) {
				return false, nil
			}
			if err := admin.Get(ctx, client.ObjectKeyFromObject(legacy), &p); !apierrors.IsNotFound(err) {
				return false, err
			}
			return true, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	stop := start()
	verify()
	stop()
	var drift netv1.NetworkPolicy
	if err := admin.Get(ctx, denyKey, &drift); err != nil {
		t.Fatal(err)
	}
	drift.Spec.Ingress = legacy.Spec.Ingress
	if err := admin.Update(ctx, &drift); err != nil {
		t.Fatal(err)
	}
	stop = start()
	defer stop()
	verify()

	// Give the old writer real permission on this namespace; its request
	// must still be denied by admission during version overlap.
	role := &rbac.Role{ObjectMeta: metav1.ObjectMeta{Name: "legacy-writer", Namespace: ns.Name}, Rules: []rbac.PolicyRule{{APIGroups: []string{"networking.k8s.io"}, Resources: []string{"networkpolicies"}, Verbs: []string{"create"}}}}
	if err := admin.Create(ctx, role); err != nil {
		t.Fatal(err)
	}
	binding := &rbac.RoleBinding{ObjectMeta: role.ObjectMeta, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: role.Name}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: "os-internal", Namespace: "os-framework"}}}
	binding.ResourceVersion = ""
	binding.UID = ""
	if err := admin.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	old := rest.CopyConfig(cfg)
	old.Impersonate.UserName = "system:serviceaccount:os-framework:os-internal"
	oldClient, err := client.New(old, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	probe := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "rbac-probe", Namespace: ns.Name}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	if err := oldClient.Create(ctx, probe); err != nil {
		t.Fatalf("old writer control request: %v", err)
	}
	probe.ObjectMeta = metav1.ObjectMeta{Name: "app-np", Namespace: ns.Name}
	if err := oldClient.Create(ctx, probe); !apierrors.IsForbidden(err) && !apierrors.IsInvalid(err) {
		t.Fatalf("old writer could recreate retired policy: %v", err)
	}
	// A grant in an enrolled namespace must hit the bootstrap admission guard
	// even before Helm installs the framework.
	probe.ObjectMeta = metav1.ObjectMeta{Name: "test-mesh-grant", Namespace: ns.Name}
	probe.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "test-client"}}}}}}
	if err := oldClient.Create(ctx, probe.DeepCopy(), client.DryRunAll); err != nil {
		t.Fatalf("unenrolled control request: %v", err)
	}
	if err := admin.Get(ctx, client.ObjectKey{Name: ns.Name}, ns); err != nil {
		t.Fatal(err)
	}
	ns.Labels["traffic.olares.io/http-mesh-convergence"] = "required"
	if err := admin.Update(ctx, ns); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		err := oldClient.Create(ctx, probe.DeepCopy(), client.DryRunAll)
		if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
			return true, nil
		}
		return false, err
	}); err != nil {
		t.Fatalf("unbound identity retained enrolled mesh access: %v", err)
	}
	if err := restricted.Create(ctx, probe.DeepCopy(), client.DryRunAll); err != nil {
		t.Fatalf("controller cannot maintain enrolled ingress: %v", err)
	}

}
