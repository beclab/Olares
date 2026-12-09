package utils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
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
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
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
		data, err := os.ReadFile("testdata/legacy-framework/" + file.name)
		require.NoError(t, err)
		initial.Chart.Templates = append(initial.Chart.Templates, &chart.File{Name: "templates/" + file.name, Data: data})
	}
	client := &appServiceCutoverKubeClient{PrintingKubeClient: fake.PrintingKubeClient{Out: io.Discard}}
	cfg := &action.Configuration{
		Capabilities: chartutil.DefaultCapabilities,
		Releases:     storage.Init(driver.NewMemory()),
		KubeClient:   client,
		Log:          t.Logf,
	}
	require.NoError(t, cfg.Releases.Create(initial))
	deployed := func() *release.Release {
		t.Helper()
		current, err := cfg.Releases.Deployed(frameworkRelease)
		require.NoError(t, err)
		return current
	}
	upgrade := func(current *release.Release, values map[string]any) error {
		return updatePreparedFramework(t.Context(), cfg, current, nil, values)
	}
	unattached := errors.New("Market HTTPRoute is not accepted")
	missingRead := errors.New("Market bootstrap read is not accepted")
	unready := errors.New("Market deployment did not become ready")
	missingLifecycle := errors.New("Market lifecycle route has not been accepted")
	policyErr, readErr, rolloutErr := unattached, missingRead, unready
	lifecycleErr := missingLifecycle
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
		lifecycle: func() error {
			if rolloutErr != nil {
				t.Fatal("lifecycle check ran before the strict Market was ready")
			}
			return lifecycleErr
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
	if err := finishMarketBackend(cfg, checks, upgrade); !errors.Is(err, missingLifecycle) || deployed().Version != 4 {
		t.Fatalf("missing lifecycle policy did not fail verification of the current strict release: %v", err)
	}
	lifecycleErr = nil
	for range 2 {
		if err := finishMarketBackend(cfg, checks, upgrade); err != nil || deployed().Version != 4 {
			t.Fatalf("Market cutover did not converge on retry: %v", err)
		}
	}
	pending := *deployed()
	pending.Version++
	pending.Info = &release.Info{Status: release.StatusPendingUpgrade}
	require.NoError(t, cfg.Releases.Create(&pending))
	if err := finishMarketBackend(cfg, marketCutoverChecks{}, nil); err == nil || !strings.Contains(err.Error(), "pending-upgrade") {
		t.Fatalf("existing strict Market accepted an in-flight Helm revision: %v", err)
	}
}

func TestMarketLifecycleWaitSkipsInactiveTenants(t *testing.T) {
	deleted := marketLifecycleUser("removed", "Created", "completed")
	now := metav1.Now()
	deleted.SetDeletionTimestamp(&now)
	for _, users := range [][]runtime.Object{
		nil,
		{
			marketLifecycleUser("fresh", "Created", "pending"),
			marketLifecycleUser("initializing", "Pending", "completed"),
			marketLifecycleUser(strings.Repeat("a", 52), "Created", "completed"),
			marketLifecycleUser("invalid.name", "Created", "completed"),
			deleted,
		},
	} {
		client := marketLifecycleFake(users...)
		require.NoError(t, waitForMarketLifecycle(t.Context(), client))
		for _, action := range client.Actions() {
			if action.GetResource().Resource != "users" {
				t.Fatalf("checked policies for inactive tenant: %v", action)
			}
		}
	}
}

func TestMarketLifecycleWaitRequiresAcceptedRouteAndExactGrants(t *testing.T) {
	policies := marketLifecycleChartObjects(t)
	for _, tc := range []struct {
		name, kind, pending string
		drop                bool
		change              func(*unstructured.Unstructured)
	}{
		{name: "ready"},
		{name: "Linkerd acceptance without generation", kind: "HTTPRoute", change: func(obj *unstructured.Unstructured) {
			status := obj.Object["status"].(map[string]any)
			parent := status["parents"].([]any)[0].(map[string]any)
			delete(parent["conditions"].([]any)[0].(map[string]any), "observedGeneration")
		}},
		{name: "missing route", kind: "HTTPRoute", drop: true, pending: "httproutes"},
		{name: "unaccepted route", kind: "HTTPRoute", pending: "httproutes", change: func(obj *unstructured.Unstructured) {
			delete(obj.Object, "status")
		}},
		{name: "stale acceptance", kind: "HTTPRoute", pending: "httproutes", change: func(obj *unstructured.Unstructured) {
			obj.SetGeneration(obj.GetGeneration() + 1)
		}},
		{name: "wrong parent", kind: "HTTPRoute", pending: "httproutes", change: func(obj *unstructured.Unstructured) {
			spec := obj.Object["spec"].(map[string]any)
			spec["parentRefs"].([]any)[0].(map[string]any)["name"] = "another-server"
		}},
		{name: "broader route", kind: "HTTPRoute", pending: "httproutes", change: func(obj *unstructured.Unstructured) {
			spec := obj.Object["spec"].(map[string]any)
			matches := spec["rules"].([]any)[0].(map[string]any)["matches"].([]any)
			delete(matches[0].(map[string]any), "headers")
		}},
		{name: "broader identity", kind: "MeshTLSAuthentication", pending: "meshtlsauthentications", change: func(obj *unstructured.Unstructured) {
			obj.Object["spec"] = map[string]any{"identities": []any{"*"}}
		}},
		{name: "wrong authorization target", kind: "AuthorizationPolicy", pending: "authorizationpolicies", change: func(obj *unstructured.Unstructured) {
			spec := obj.Object["spec"].(map[string]any)
			spec["targetRef"].(map[string]any)["name"] = "market-lifecycle-another-tenant"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := []runtime.Object{
				marketLifecycleUser("alice", "Created", "completed"),
				marketLifecycleUser("fresh", "Created", ""),
			}
			for _, policy := range policies {
				obj := policy.DeepCopy()
				if tc.kind == obj.GetKind() {
					if tc.drop {
						continue
					}
					tc.change(obj)
				}
				objects = append(objects, obj)
			}
			client := marketLifecycleFake(objects...)
			if tc.pending == "" {
				require.NoError(t, waitForMarketLifecycle(t.Context(), client))
				return
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			defer cancel()
			err := waitForMarketLifecycle(ctx, client)
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), tc.pending+"/market-lifecycle-alice") {
				t.Fatalf("incomplete lifecycle was accepted or did not identify the pending resource: %v", err)
			}
		})
	}
}

func marketLifecycleUser(name, state, wizard string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": iamv1alpha2.SchemeGroupVersion.String(),
		"kind":       "User",
		"metadata": map[string]any{
			"name": name,
			"annotations": map[string]any{
				"bytetrade.io/wizard-status": wizard,
			},
		},
		"status": map[string]any{"state": state},
	}}
}

func marketLifecycleFake(objects ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		iamv1alpha2.SchemeGroupVersion.WithResource("users"): "UserList",
	}, objects...)
}

func marketLifecycleChartObjects(t *testing.T) []*unstructured.Unstructured {
	t.Helper()
	data, err := os.ReadFile("testdata/legacy-framework/appservice_api_mesh.yaml")
	require.NoError(t, err)
	template := &chart.File{Name: "templates/appservice_api_mesh.yaml", Data: data}
	rev := &release.Release{
		Name: frameworkRelease, Namespace: frameworkRelease,
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: frameworkRelease, Version: "1.0.0"}, Templates: []*chart.File{template}},
		Config: map[string]any{
			"appServiceAPI":     map[string]any{"strict": true, "tenants": []any{"alice"}, "marketLifecycleTenants": []any{"alice"}},
			"marketBackendMTLS": map[string]any{"prepare": true, "activate": true, "tenants": []any{"alice"}},
		},
	}
	manifest, err := appServicePolicyManifest(rev)
	require.NoError(t, err)
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	var objects []*unstructured.Unstructured
	for {
		var obj unstructured.Unstructured
		if err := decoder.Decode(&obj); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if obj.GetName() != "market-lifecycle-alice" {
			continue
		}
		if obj.GetKind() == "HTTPRoute" {
			obj.SetGeneration(3)
			parents, _, _ := unstructured.NestedSlice(obj.Object, "spec", "parentRefs")
			obj.Object["status"] = map[string]any{"parents": []any{map[string]any{
				"controllerName": "linkerd.io/policy-controller",
				"parentRef":      parents[0],
				"conditions": []any{map[string]any{
					"type": "Accepted", "status": "True", "observedGeneration": int64(3),
				}},
			}}}
		}
		objects = append(objects, &obj)
	}
	if len(objects) != 3 {
		t.Fatalf("expected three Market lifecycle policy objects, got %d", len(objects))
	}
	return objects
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
	require.NoError(t, cfg.Releases.Create(current))
	require.NoError(t, finishMarketBackend(cfg, marketCutoverChecks{}, nil))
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

func waitForMarketLifecycle(ctx context.Context, policy dynamic.Interface) error {
	// The tenant reconciler can wait up to two minutes before revisiting
	// a user observed before the strict Market replicas became ready.
	pending := ""
	err := wait.PollUntilContextTimeout(ctx, time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		var err error
		pending, err = observation.MarketLifecycle(ctx, policy)
		return pending == "", err
	})
	if err != nil {
		return fmt.Errorf("verify active tenants' Market lifecycle policy (pending %q): %w", pending, err)
	}
	return nil
}
