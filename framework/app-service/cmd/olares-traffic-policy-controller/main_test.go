package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	kubeconfig "k8s.io/client-go/tools/clientcmd/api"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// A broken kubeconfig must stop the process before it can serve readiness.
func TestControllerRejectsInvalidKubeconfig(t *testing.T) {
	if os.Getenv("OLARES_TEST_NP_BAD_CONFIG") == "1" {
		main()
		return
	}
	path := filepath.Join(t.TempDir(), "invalid-kubeconfig")
	require.NoError(t, os.WriteFile(path, []byte("apiVersion: ["), 0600))
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestControllerRejectsInvalidKubeconfig$")
	cmd.Env = append(os.Environ(), "KUBECONFIG="+path, "OLARES_TEST_NP_BAD_CONFIG=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(out, []byte("invalid-kubeconfig")) {
		t.Fatalf("expected a startup error identifying the configuration: %v %s", err, out)
	}
}

// The fixture starts without Olares or Linkerd CRDs, scheduler, CNI or existing
// kubeconfig. Real API admission and RBAC apply to each reconciliation.
func TestStandaloneColdStartUpgradeAndRestart(t *testing.T) {
	if os.Getenv("OLARES_TEST_NP_CHILD") == "1" {
		cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
		require.NoError(t, err)
		require.NoError(t, runWithSource(ctrl.SetupSignalHandler(), cfg, "0", openHistoricalSource))
		return
	}
	assets := os.Getenv("OLARES_NP_ENVTEST_ASSETS")
	if assets == "" {
		t.Skip("set OLARES_NP_ENVTEST_ASSETS to Kubernetes 1.33 envtest binaries")
	}
	testEnv := &envtest.Environment{BinaryAssetsDirectory: assets}
	cfg, err := testEnv.Start()
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := testEnv.Stop(); err != nil {
			t.Error(err)
		}
	})
	admin, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	require.NoError(t, err)
	ctx, finish := context.WithTimeout(t.Context(), 330*time.Second)
	defer finish()
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-alice"}}
	require.NoError(t, admin.Create(ctx, ns))
	legacy := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "app-np"}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}, Ingress: []netv1.NetworkPolicyIngressRule{{}}}}
	require.NoError(t, admin.Create(ctx, legacy))
	gpu := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-gpu"}}
	require.NoError(t, admin.Create(ctx, gpu))
	gpuPolicy := func(name, owner string) *netv1.NetworkPolicy {
		return &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: gpu.Name, Name: name, Labels: map[string]string{catalog.OwnerLabel: owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	}
	custom := gpuPolicy("gpu-private-ingress", "gpu-operator")
	custom.Spec.PodSelector.MatchLabels = map[string]string{"app": "gpu-private"}
	for _, p := range []*netv1.NetworkPolicy{custom, gpuPolicy("olares-namespace-default-deny-ingress", "olares-network-policy"), gpuPolicy("transport-internal-mesh", catalog.Owner), gpuPolicy("transport-internal-udp", catalog.Owner)} {
		require.NoError(t, admin.Create(ctx, p))
	}
	file, err := os.Open("../../../../cli/pkg/bootstrap/trafficpolicy/olares-traffic-policy-controller.yaml")
	require.NoError(t, err)
	defer file.Close()
	decoder := yaml.NewYAMLOrJSONDecoder(file, 4096)
	for {
		obj := &unstructured.Unstructured{}
		err := decoder.Decode(obj)
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if obj.GetKind() == "CustomResourceDefinition" {
			versions := obj.Object["spec"].(map[string]any)["versions"].([]any)
			properties := versions[0].(map[string]any)["schema"].(map[string]any)["openAPIV3Schema"].(map[string]any)["properties"].(map[string]any)["spec"].(map[string]any)["properties"].(map[string]any)
			properties["receiverHTTP"] = properties["frameworkHTTP"]
		}
		if obj.GetKind() == "ConfigMap" && obj.GetName() == catalog.Owner {
			obj.SetLabels(map[string]string{catalog.OwnerLabel: catalog.Owner})
			obj.SetAnnotations(map[string]string{"traffic.olares.io/platform-bootstrap": "pending"})
		}
		if err := admin.Create(ctx, obj); err != nil {
			t.Fatalf("bootstrap %s: %v", obj.GetKind(), err)
		}
	}
	controller := rest.CopyConfig(cfg)
	controller.Impersonate.UserName = "system:serviceaccount:kube-system:olares-traffic-policy-controller"
	restricted, err := client.New(controller, client.Options{})
	require.NoError(t, err)
	if err := restricted.List(ctx, &core.SecretList{}); !apierrors.IsForbidden(err) {
		t.Fatalf("controller can read secrets: %v", err)
	}
	if err := restricted.Create(ctx, &rbac.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "rbac-probe"}}); !apierrors.IsForbidden(err) {
		t.Fatalf("controller can change RBAC: %v", err)
	}
	holderConfig, holderUID := boundPolicyPod(t, ctx, cfg, admin, "policy-controller-fixture")
	kc := kubeconfig.NewConfig()
	kc.Clusters["fixture"] = &kubeconfig.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	kc.AuthInfos["controller"] = &kubeconfig.AuthInfo{Token: holderConfig.BearerToken}
	kc.Contexts["fixture"] = &kubeconfig.Context{Cluster: "fixture", AuthInfo: "controller"}
	kc.CurrentContext = "fixture"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, clientcmd.WriteToFile(*kc, path))
	legacyCatalog, err := os.ReadFile("../../networkpolicy/systemrules/testdata/legacy-activation.json")
	require.NoError(t, err)
	dc, err := dynamic.NewForConfig(holderConfig)
	require.NoError(t, err)
	kube, err := kubernetes.NewForConfig(holderConfig)
	require.NoError(t, err)
	// Exercise migration from a pre-existing, controller-owned singleton.
	// The production bootstrap must not synthesize one without a delivery.
	_, err = platform.Bootstrap(ctx, kube, dc)
	require.Error(t, err)
	installHistoricalSource(t, ctx, kube, dc)
	enrolled, err := dc.Resource(platform.Resource).Get(ctx, platform.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Error(t, admin.Delete(ctx, enrolled, client.DryRunAll))
	require.Error(t, restricted.Update(ctx, enrolled.DeepCopy(), client.DryRunAll))
	start := func(raw, mode string) func() {
		var obj unstructured.Unstructured
		obj.SetGroupVersionKind(platform.Resource.GroupVersion().WithKind("PlatformTrafficPolicy"))
		require.NoError(t, admin.Get(ctx, client.ObjectKey{Name: platform.Name}, &obj))
		var cfg map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &cfg))
		require.NoError(t, unstructured.SetNestedField(obj.Object, cfg, "spec", "activation"))
		require.NoError(t, admin.Update(ctx, &obj))
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStandaloneColdStartUpgradeAndRestart$")
		// go test passes its coverage directory as a flag. Forward it so
		// the parent includes the real controller process in its profile.
		if dir := os.Getenv("GOCOVERDIR"); testing.CoverMode() != "" && dir != "" {
			cmd.Args = append(cmd.Args, "-test.gocoverdir="+dir)
		}
		cmd.Env = append(os.Environ(), "OLARES_TEST_NP_CHILD=1", "POD_UID="+holderUID, "KUBECONFIG="+path, "OLARES_TENANT_PROXY="+mode)
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		require.NoError(t, cmd.Start())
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
			var gpuPolicies netv1.NetworkPolicyList
			if err := admin.List(ctx, &gpuPolicies, client.InNamespace(gpu.Name)); err != nil {
				return false, err
			}
			return len(gpuPolicies.Items) == 1 && gpuPolicies.Items[0].UID == custom.UID && gpuPolicies.Items[0].ResourceVersion == custom.ResourceVersion, nil
		})
		require.NoError(t, err)
	}
	stop := start(string(legacyCatalog), "")
	func() {
		defer stop()
		verify()
		verifyBaselineReceipt(t, ctx, cfg, admin)
		verifyLateRouteAPI(t, ctx, cfg, admin)
		verifyWizardCutover(t, ctx, cfg, admin, restricted, ns)
		verifyReleaseMesh(t, ctx, cfg, admin)
		verifyLegacyReview(t, ctx, cfg)
		verifyProjectionWriter(t, ctx, cfg, holderConfig, admin)
		verifyDefaultApprovals(t, ctx, cfg, admin)
		verifyLivePlatformHTTP(t, ctx, admin)
	}()
	var drift netv1.NetworkPolicy
	require.NoError(t, admin.Get(ctx, denyKey, &drift))
	drift.Spec.Ingress = legacy.Spec.Ingress
	require.NoError(t, restricted.Update(ctx, &drift))
	stop = start(systemrules.Release(), "retired")
	defer stop()
	verify()
	verifyNativeActivation(t, ctx, admin)
	restored, err := dc.Resource(platform.Resource).Get(ctx, platform.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, enrolled.GetUID(), restored.GetUID())
	caller, found, err := unstructured.NestedString(restored.Object, "spec", "callers", "fixture-reader", "serviceAccount")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "report-reader", caller)

	// Give both principals real RBAC access. Match the admission policy name in
	// every denial to distinguish enforcement from a missing RBAC permission.
	role := &rbac.Role{ObjectMeta: metav1.ObjectMeta{Name: "legacy-writer", Namespace: ns.Name}, Rules: []rbac.PolicyRule{{APIGroups: []string{netv1.GroupName}, Resources: []string{"networkpolicies"}, Verbs: []string{"create", "update", "delete"}}}}
	require.NoError(t, admin.Create(ctx, role))
	subjects := []rbac.Subject{
		{Kind: "ServiceAccount", Name: "os-internal", Namespace: "os-framework"},
		{Kind: "ServiceAccount", Name: "namespace-controller", Namespace: "kube-system"},
	}
	binding := &rbac.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: role.Name, Namespace: ns.Name}, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: role.Name}, Subjects: subjects}
	require.NoError(t, admin.Create(ctx, binding))
	as := func(name string) client.Client {
		cfg := rest.CopyConfig(cfg)
		cfg.Impersonate.UserName = name
		c, err := client.New(cfg, client.Options{})
		require.NoError(t, err)
		return c
	}
	old := as("system:serviceaccount:os-framework:os-internal")
	gc := as("system:serviceaccount:kube-system:namespace-controller")
	denied := func(err error) {
		t.Helper()
		if !(apierrors.IsForbidden(err) || apierrors.IsInvalid(err)) || !strings.Contains(err.Error(), "dedicated network policy controller") {
			t.Fatalf("expected rejection by the NetworkPolicy admission policy, got %v", err)
		}
	}
	for _, name := range []string{"app-np", "olares-route-old-http-egress", "grant-old-transport-target-ingress", "third-party-policy"} {
		p := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns.Name}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
		denied(old.Create(ctx, p.DeepCopy(), client.DryRunAll))
	}
	probe := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "transport-probe", Namespace: ns.Name}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	require.NoError(t, restricted.Create(ctx, probe))
	denied(old.Update(ctx, probe.DeepCopy(), client.DryRunAll))
	denied(old.Delete(ctx, probe.DeepCopy(), client.DryRunAll))
	denied(gc.Delete(ctx, probe.DeepCopy(), client.DryRunAll))
	require.NoError(t, admin.Delete(ctx, ns))
	denied(old.Delete(ctx, probe.DeepCopy(), client.DryRunAll))
	if err := wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		err := gc.Delete(ctx, probe.DeepCopy(), client.DryRunAll)
		if err != nil && strings.Contains(err.Error(), "dedicated network policy controller") {
			return false, nil // admission's namespace informer may still be catching up
		}
		return err == nil, err
	}); err != nil {
		t.Fatalf("namespace controller could not clean up a terminating namespace: %v", err)
	}
}

// The controller starts with core resources only. Installing the application
// CRD later must admit its receiver without requiring an SRR or a scheduled Pod.
func verifyLateRouteAPI(t *testing.T, ctx context.Context, cfg *rest.Config, c client.Client) {
	t.Helper()
	root := "../../.olares/config/cluster/crds/"
	if _, err := envtest.InstallCRDs(cfg, envtest.CRDInstallOptions{Paths: []string{root + "app.bytetrade.io_applications.yaml", root + "gateway.olares.io_sharedrouteregistries.yaml"}, ErrorIfPathMissing: true}); err != nil {
		t.Fatal(err)
	}
	require.NoError(t, app.AddToScheme(c.Scheme()))
	require.NoError(t, srr.AddToScheme(c.Scheme()))
	create := func(obj client.Object) {
		t.Helper()
		require.NoError(t, c.Create(ctx, obj))
	}
	const ns = "user-space-bob"
	create(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
	svc := &core.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "fixture"}, Spec: core.ServiceSpec{Selector: map[string]string{"app": "fixture"}, Ports: []core.ServicePort{{Name: "http", Port: 8080}}}}
	create(svc)
	a := &app.Application{ObjectMeta: metav1.ObjectMeta{Name: "fixture", Annotations: map[string]string{gateway.AnnotationRouteMode: "gateway"}}, Spec: app.ApplicationSpec{Name: "fixture", Appid: "fixture", Namespace: ns, Owner: "bob", Entrances: []app.Entrance{{Name: "web", Host: "fixture", Port: 8080}}}}
	create(a)
	key := client.ObjectKey{Namespace: ns, Name: "mesh-entry-fixture-8080"}
	var current netv1.NetworkPolicy
	if err := wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		err := c.Get(ctx, key, &current)
		return err == nil, client.IgnoreNotFound(err)
	}); err != nil {
		t.Fatal(err)
	}
	if owner := metav1.GetControllerOf(&current); owner == nil || owner.UID != svc.UID || len(current.Spec.Ingress) != 1 || len(current.Spec.Egress) != 0 || len(current.Spec.PolicyTypes) != 1 || current.Spec.PolicyTypes[0] != netv1.PolicyTypeIngress {
		t.Fatal("missing service-owned ingress contract")
	}
	rev := current.ResourceVersion
	route := &srr.SharedRouteRegistry{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "fixture"}, Spec: srr.SharedRouteRegistrySpec{EntranceClass: srr.EntranceClassApplication, HostPatterns: []string{"fixture.example.org"}, Upstream: srr.UpstreamRef{ServiceName: "fixture", Port: 8080}}}
	create(route)
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		if !assert.NoError(check, c.Get(ctx, client.ObjectKeyFromObject(route), route)) || !assert.NotNil(check, route.Status.Traffic) {
			return
		}
		assert.False(check, route.Status.Traffic.Serving, "an unscheduled backend must not be marked as serving")
	}, 40*time.Second, 200*time.Millisecond)
	forged := route.DeepCopy()
	forged.Status.Traffic.Serving = true
	require.ErrorContains(t, c.Status().Update(ctx, forged, client.DryRunAll), "Only the traffic policy controller may attest")
	require.NoError(t, c.Delete(ctx, route))
	if err := c.Get(ctx, key, &current); err != nil || current.ResourceVersion != rev {
		t.Fatal("route withdrawal modified shared ingress", err)
	}
	require.NoError(t, c.Delete(ctx, a))
	if err := wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		err := c.Get(ctx, key, &current)
		return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
	}); err != nil {
		t.Fatal(err)
	}
	var all netv1.NetworkPolicyList
	require.NoError(t, c.List(ctx, &all))
	for _, p := range all.Items {
		if len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != netv1.PolicyTypeIngress || len(p.Spec.Egress) > 0 || p.Labels["gateway.olares.io/transport-route"] != "" {
			t.Fatalf("unexpected native policy %s/%s", p.Namespace, p.Name)
		}
	}
}
