package utils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestLegacyChartActivatesAppService6755(t *testing.T) {
	workload, err := os.ReadFile("testdata/legacy-framework/appservice_deploy.yaml")
	require.NoError(t, err)

	for _, failure := range []string{"none", "app-service rollout", "apply"} {
		var applyErr, verifyErr error
		switch failure {
		case "app-service rollout":
			verifyErr = errors.New("strict app-service did not become ready")
		case "apply":
			applyErr = errors.New("framework update failed")
		}
		client := &appServiceCutoverKubeClient{PrintingKubeClient: fake.PrintingKubeClient{Out: io.Discard}, applyErr: applyErr}
		cfg := &action.Configuration{Capabilities: chartutil.DefaultCapabilities, Releases: storage.Init(driver.NewMemory()), KubeClient: client, Log: t.Logf}
		c := &chart.Chart{Metadata: &chart.Metadata{Name: frameworkRelease, Version: "1.0.0", APIVersion: "v2"}, Templates: []*chart.File{{Name: "templates/appservice_deploy.yaml", Data: workload}}}
		values := map[string]any{"rootPath": "/olares"}
		require.NoError(t, PrepareAppServiceAPIValues(cfg, frameworkRelease, values, []AppServiceAPITenant{{Name: "alice", Role: "owner"}}))
		prepared := &release.Release{Name: frameworkRelease, Namespace: frameworkRelease, Version: 1, Chart: c, Info: &release.Info{Status: release.StatusDeployed}, Config: values}
		require.NoError(t, cfg.Releases.Create(prepared))
		called := false
		err := activatePreparedFramework(t.Context(), cfg, prepared, nil, func() error {
			active, err := cfg.Releases.Deployed(frameworkRelease)
			if err != nil {
				return err
			}
			api := active.Config["appServiceAPI"].(map[string]any)
			if active.Version != 2 || api["strict"] != true || !reflect.DeepEqual(api["tenants"], values["appServiceAPI"].(map[string]any)["tenants"]) || !strings.Contains(active.Manifest, "traffic.olares.io/app-service-api-mtls: required") || !strings.Contains(active.Manifest, "config.linkerd.io/default-inbound-policy: deny") || !strings.Contains(active.Manifest, "linkerd.io/inject: enabled") {
				t.Fatal("strict revision lost enrollment or did not render")
			}
			called = true
			return verifyErr
		})
		wantErr := verifyErr
		if applyErr != nil {
			wantErr = applyErr
		}
		if called != (applyErr == nil) || !errors.Is(err, wantErr) {
			t.Fatalf("%s: activation verification called=%t, error=%v", failure, called, err)
		}
		end, err := cfg.Releases.Last(frameworkRelease)
		if err != nil || end.Version != 2 || end.Config["appServiceAPI"].(map[string]any)["strict"] != true || end.Config["marketBackendMTLS"] != nil || end.Config["authBackendHTTPMesh"] != nil {
			t.Fatal("strict target lost after verification", err)
		}
		if (end.Info.Status == release.StatusFailed) != (applyErr != nil) {
			t.Fatal("unexpected rollout status", end.Info.Status)
		}

	}
}

type appServiceCutoverKubeClient struct {
	fake.PrintingKubeClient
	applyErr error
}

func (c *appServiceCutoverKubeClient) Wait(kube.ResourceList, time.Duration) error {
	return errors.New("an unrelated os-framework workload is not ready")
}

func (c *appServiceCutoverKubeClient) Update(original, modified kube.ResourceList, force bool) (*kube.Result, error) {
	if c.applyErr != nil {
		return &kube.Result{}, c.applyErr
	}
	return c.PrintingKubeClient.Update(original, modified, force)
}

func TestLegacy6755ChartReadiness(t *testing.T) {
	data, err := os.ReadFile("testdata/legacy-framework/appservice_api_mesh.yaml")
	require.NoError(t, err)
	c := &chart.Chart{Metadata: &chart.Metadata{Name: frameworkRelease, Version: "1.0.0"}, Templates: []*chart.File{{Name: "templates/deploy/appservice_api_mesh.yaml", Data: data}}}
	rev := &release.Release{Name: frameworkRelease, Namespace: frameworkRelease, Chart: c, Config: map[string]any{"appServiceAPI": map[string]any{"strict": true, "tenants": []any{"alice"}, "userProvisioners": []any{"alice"}}}}
	manifest, err := appServicePolicyManifest(rev)
	require.NoError(t, err)
	d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	var objs []runtime.Object
	for {
		var obj unstructured.Unstructured
		err := d.Decode(&obj)
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if obj.GetKind() == "HTTPRoute" {
			parents, _, _ := unstructured.NestedSlice(obj.Object, "spec", "parentRefs")
			obj.Object["status"] = map[string]any{"parents": []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": parents[0], "conditions": []any{map[string]any{"type": "Accepted", "status": "True"}}}}}
		}
		if obj.GetName() != "" {
			objs = append(objs, &obj)
		}
	}
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), objs...)
	require.NoError(t, waitForFrameworkAppServiceRoutes(t.Context(), fixtureReview(client), manifest))
	// Retry over a deployed strict revision must recheck the complete policy
	// and workload readiness without creating another revision or relaxing the listener.
	rev.Version = 1
	rev.Info = &release.Info{Status: release.StatusDeployed}
	cfg := &action.Configuration{Releases: storage.Init(driver.NewMemory())}
	require.NoError(t, cfg.Releases.Create(rev))
	rolloutErr := errors.New("strict app-service did not become ready")
	if err := finishAppServiceAPI(t.Context(), cfg, fixtureReview(client), func() error { return rolloutErr }); !errors.Is(err, rolloutErr) {
		t.Fatalf("strict retry accepted an unready app-service: %v", err)
	}
	probed := false
	if err := finishAppServiceAPI(t.Context(), cfg, fixtureReview(client), func() error { probed = true; return nil }); err != nil || !probed {
		t.Fatal("strict retry did not verify", err)
	}
	latest, err := cfg.Releases.Last(frameworkRelease)
	if err != nil || latest.Version != 1 {
		t.Fatal("strict retry changed release history", err)
	}
	res := client.Resource(schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1alpha1", Resource: "meshtlsauthentications"}).Namespace(frameworkRelease)
	authn, err := res.Get(t.Context(), "market-status-version", metav1.GetOptions{})
	require.NoError(t, err)
	authn.Object["spec"] = map[string]any{"identities": []any{"*"}}
	if _, err := res.Update(t.Context(), authn, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := waitForFrameworkAppServiceRoutes(ctx, fixtureReview(client), manifest); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("incorrect identity passed readiness: %v", err)
	}
	err = finishAppServiceAPI(ctx, cfg, fixtureReview(client), func() error { t.Fatal("probed before policy was ready"); return nil })
	if err == nil {
		t.Fatal("unready policy did not stop strict retry")
	}
	latest, err = cfg.Releases.Last(frameworkRelease)
	if err != nil || latest.Version != 1 {
		t.Fatal("unready policies changed release", err)
	}
	if _, err := appServicePolicyManifest(&release.Release{Chart: &chart.Chart{}}); err == nil {
		t.Fatal("accepted missing 6755 template")
	}
	if err := waitForFrameworkAppServiceRoutes(t.Context(), fixtureReview(client), ""); err == nil {
		t.Fatal("accepted empty 6755 route inventory")
	}

}

func TestStoredFrameworkInventoryScopesHistoricalChart(t *testing.T) {
	f := &chart.File{Name: "templates/deploy/appservice_api_mesh.yaml", Data: []byte("{{ fail \"never execute stored chart instructions\" }}")}
	rev := &release.Release{Chart: &chart.Chart{Metadata: &chart.Metadata{Name: frameworkRelease}, Templates: []*chart.File{f}},
		Manifest: "---\n# Source: os-framework/templates/deploy/appservice_api_mesh.yaml\nkind: Server\nmetadata:\n  name: retained\n---\n# Source: os-framework/templates/unrelated.yaml\nkind: Service\nmetadata:\n  name: other\n"}
	manifest, err := appServicePolicyManifest(rev)
	if err != nil || !strings.Contains(manifest, "name: retained") || strings.Contains(manifest, "name: other") {
		t.Fatalf("incorrect historical inventory: %v %s", err, manifest)
	}
}

func fixtureReview(dc dynamic.Interface) observation.ReviewFunc {
	return func(ctx context.Context, q observation.Review) (string, error) {
		var decision string
		err := wait.PollUntilContextTimeout(ctx, time.Millisecond, time.Second, true, func(ctx context.Context) (bool, error) {
			var err error
			decision, err = q.Evaluate(ctx, dc)
			if err != nil && q.Check == "prepared" {
				return false, nil
			}
			if decision == "conflict" {
				return false, fmt.Errorf("policy conflict")
			}
			return decision != "", err
		})
		return decision, err
	}
}
