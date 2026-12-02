package utils

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func TestMarketCutoverWaitsForReadPolicyAndResumesStrictRollout(t *testing.T) {
	initial := &release.Release{
		Name: frameworkRelease, Namespace: frameworkRelease, Version: 1,
		Info:  &release.Info{Status: release.StatusDeployed},
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: frameworkRelease, Version: "1.0.0", APIVersion: "v2"}},
		Config: map[string]any{
			"appServiceAPI": map[string]any{"strict": true, "tenants": []any{"alice"}},
		},
	}
	for _, file := range []struct{ name, packagePath string }{
		{marketPolicyTemplate, "market"},
		{"appservice_api_mesh.yaml", "app-service"},
	} {
		data, err := os.ReadFile("../../../framework/" + file.packagePath + "/.olares/config/cluster/deploy/" + file.name)
		if err != nil {
			t.Fatal(err)
		}
		initial.Chart.Templates = append(initial.Chart.Templates, &chart.File{Name: "templates/" + file.name, Data: data})
	}
	client := &appServiceCutoverKubeClient{PrintingKubeClient: fake.PrintingKubeClient{Out: io.Discard}}
	cfg := &action.Configuration{
		Capabilities: chartutil.DefaultCapabilities,
		Releases:     storage.Init(driver.NewMemory()),
		KubeClient:   client,
		Log:          t.Logf,
	}
	if err := cfg.Releases.Create(initial); err != nil {
		t.Fatal(err)
	}
	deployed := func() *release.Release {
		t.Helper()
		current, err := cfg.Releases.Deployed(frameworkRelease)
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	upgrade := func(current *release.Release, values map[string]any) error {
		return updatePreparedFramework(t.Context(), cfg, current, nil, values)
	}
	unattached := errors.New("Market HTTPRoute is not accepted")
	missingRead := errors.New("Market bootstrap read is not accepted")
	unready := errors.New("Market deployment did not become ready")
	policyErr, readErr, rolloutErr := unattached, missingRead, unready
	checks := marketCutoverChecks{
		appService: func() error { return nil },
		policies: func(manifest string) error {
			if !strings.Contains(manifest, "name: market-chart-read") || !strings.Contains(manifest, "name: market-provider-alice") {
				t.Fatal("prepared policy inventory is incomplete")
			}
			return policyErr
		},
		market: func() error {
			current := deployed()
			api := current.Config["appServiceAPI"].(map[string]any)
			if _, exists := api["marketLifecycleTenants"]; exists {
				t.Fatal("Market tenant write authorization must remain with the tenant reconciler")
			}
			return rolloutErr
		},
		appServiceRoutes: func(manifest string) error {
			for _, name := range []string{"market-chart-admins", "market-cluster-apps", "market-chart-values"} {
				if !strings.Contains(manifest, "name: "+name) {
					t.Fatalf("missing final Market read %s", name)
				}
			}
			if strings.Contains(manifest, "name: market-lifecycle-alice") {
				t.Fatal("Helm duplicated tenant-controlled lifecycle permissions")
			}
			return readErr
		},
	}
	if err := finishMarketBackend(cfg, checks, upgrade); !errors.Is(err, unattached) || deployed().Version != 2 {
		t.Fatalf("unready policies did not stop strict deployment: %v", err)
	}
	if deployed().Config["marketBackendMTLS"].(map[string]any)["activate"] == true {
		t.Fatal("Market went strict with unready policy")
	}
	policyErr = nil
	if err := finishMarketBackend(cfg, checks, upgrade); !errors.Is(err, missingRead) || deployed().Version != 2 {
		t.Fatalf("unready bootstrap reads did not stop strict deployment: %v", err)
	}
	readErr = nil
	applyErr := errors.New("Helm failed to complete the Market rollout")
	client.applyErr = applyErr
	if err := finishMarketBackend(cfg, checks, upgrade); !errors.Is(err, applyErr) || deployed().Version != 2 {
		t.Fatalf("failed activation changed deployed Market stage: %v", err)
	}
	client.applyErr = nil
	if err := finishMarketBackend(cfg, checks, upgrade); !errors.Is(err, unready) || deployed().Version != 4 {
		t.Fatalf("unready deployment did not fail activation verification: %v", err)
	}
	rolloutErr = nil
	for range 2 {
		if err := finishMarketBackend(cfg, checks, upgrade); err != nil || deployed().Version != 4 {
			t.Fatalf("Market cutover did not converge on retry: %v", err)
		}
	}
	pending := *deployed()
	pending.Version++
	pending.Info = &release.Info{Status: release.StatusPendingUpgrade}
	if err := cfg.Releases.Create(&pending); err != nil {
		t.Fatal(err)
	}
	if err := finishMarketBackend(cfg, marketCutoverChecks{}, nil); err == nil || !strings.Contains(err.Error(), "pending-upgrade") {
		t.Fatalf("existing strict Market accepted an in-flight Helm revision: %v", err)
	}
}

func TestMarketCutoverSkipsOlderBundleWithoutBootstrapReads(t *testing.T) {
	cfg := &action.Configuration{Releases: storage.Init(driver.NewMemory())}
	current := &release.Release{
		Name: frameworkRelease, Namespace: frameworkRelease, Version: 1,
		Info: &release.Info{Status: release.StatusDeployed},
		Chart: &chart.Chart{
			Metadata: &chart.Metadata{Name: frameworkRelease, Version: "1.0.0", APIVersion: "v2"},
			Templates: []*chart.File{
				{Name: "templates/" + marketPolicyTemplate, Data: []byte("{{/* Earlier Market listener chart. */}}")},
				{Name: "templates/appservice_api_mesh.yaml", Data: []byte("{{/* Earlier App Service policy without Market bootstrap reads. */}}")},
			},
		},
		Config: map[string]any{"appServiceAPI": map[string]any{"strict": true, "tenants": []any{"alice"}}},
	}
	if err := cfg.Releases.Create(current); err != nil {
		t.Fatal(err)
	}
	if err := finishMarketBackend(cfg, marketCutoverChecks{}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestMarketMeshRolloutRequiresNativeProxy(t *testing.T) {
	labels := map[string]string{"app": "appstore", "traffic.olares.io/market-backend-mtls": "required", "linkerd.io/control-plane-ns": "os-mesh"}
	annotations := map[string]string{"config.linkerd.io/default-inbound-policy": "deny"}
	workload := corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: annotations},
		Spec: corev1.PodSpec{
			ServiceAccountName: "market-sa",
			InitContainers: []corev1.Container{
				{Name: "linkerd-init"},
				{Name: "linkerd-proxy", RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways)},
			},
		},
	}
	deploy := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "market-deployment", Namespace: frameworkRelease, Generation: 2},
		Spec:       appsv1.DeploymentSpec{Template: workload, Replicas: ptr.To(int32(1))},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "appstore", Namespace: frameworkRelease, Labels: labels, Annotations: annotations},
		Spec:       workload.Spec,
		Status:     corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}},
	}
	client := kubefake.NewSimpleClientset(deploy, pod)
	if ready, err := marketMeshRolloutReady(t.Context(), client); err != nil || !ready {
		t.Fatalf("strict Market pod failed verification: ready=%t error=%v", ready, err)
	}
	pod.Annotations["config.linkerd.io/skip-outbound-ports"] = "6755"
	if _, err := client.CoreV1().Pods(frameworkRelease).Update(t.Context(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if ready, err := marketMeshRolloutReady(t.Context(), client); err != nil || ready {
		t.Fatalf("Market pod bypassing App Service proxy passed verification: ready=%t error=%v", ready, err)
	}
}
