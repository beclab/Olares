package utils

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/release"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestControllerInheritsDeployedAppServiceAndMarketContracts(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: frameworkRelease, Version: "1.0.0"}}
	for _, file := range []string{"appservice_api_mesh.yaml", "market_backend_mesh.yaml"} {
		data, err := os.ReadFile("testdata/legacy-framework/" + file)
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + file, Data: data})
	}
	for _, phase := range []string{fm.Prepared, fm.LegacyPreparedMarket, fm.StrictAPI, fm.PreparedMarket, fm.StrictMarket} {
		t.Run(phase, func(t *testing.T) {
			api := map[string]any{"strict": phase != fm.Prepared && phase != fm.LegacyPreparedMarket,
				"tenants": []any{"alice", "bob"}, "userProvisioners": []any{"alice"}, "systemEnvWriterTenants": []any{"bob"}}
			market := map[string]any{}
			if phase == fm.LegacyPreparedMarket || phase == fm.PreparedMarket || phase == fm.StrictMarket {
				market = map[string]any{"prepare": true, "tenants": []any{"bob"}}
			}
			if phase == fm.StrictMarket {
				market["activate"] = true
				api["marketLifecycleTenants"] = []any{"bob"}
			}
			rev := &release.Release{Name: frameworkRelease, Namespace: frameworkRelease, Chart: c,
				Config: map[string]any{"appServiceAPI": api, "marketBackendMTLS": market}}
			state, err := migrateFramework(rev.Config, []AppServiceAPITenant{{Name: "alice", Role: "owner"}, {Name: "bob", Role: "normal"}})
			if err != nil || state.Phase != phase {
				t.Fatal(state, err)
			}
			app, err := state.AppObjects()
			if err != nil {
				t.Fatal(err)
			}
			store, err := state.MarketObjects()
			if err != nil {
				t.Fatal(err)
			}
			specs := map[string]any{}
			for _, o := range slices.Concat(app, store) {
				key := o.GetKind() + "/" + o.GetName()
				if specs[key] != nil || o.GetNamespace() != frameworkRelease {
					t.Fatal(key)
				}
				specs[key] = o.Object["spec"]
			}
			for _, f := range c.Templates {
				rendered, _, err := renderLegacyFixture(rev, strings.TrimPrefix(f.Name, "templates/"))
				if err != nil {
					t.Fatal(err)
				}
				decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(rendered), 4096)
				for {
					var o unstructured.Unstructured
					err := decoder.Decode(&o)
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if _, err := fm.Resource(o.GetKind()); err != nil {
						continue
					}
					key := o.GetKind() + "/" + o.GetName()
					if !reflect.DeepEqual(specs[key], o.Object["spec"]) {
						t.Errorf("changed deployed contract %s: got %v, want %v", key, specs[key], o.Object["spec"])
					}
					delete(specs, key)
				}
			}
			if len(specs) > 0 {
				t.Errorf("%d controller policies have no deployed equivalent", len(specs))
			}
		})
	}
}

func TestPreMeshUpgradeWaitsOnlyForTrackedPolicies(t *testing.T) {
	policies := fm.TAPRObjects(false)
	old := policies[len(policies)-1].DeepCopy()
	ns := old.GetNamespace()
	gvr, _ := fm.Resource(old.GetKind())
	listKinds := map[schema.GroupVersionResource]string{gvr: old.GetKind() + "List"}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	preMesh := &release.Release{Manifest: "apiVersion: v1\nkind: Service\nmetadata:\n  name: middleware"}
	if err := waitForReleaseHandoff(t.Context(), dc, preMesh, ns, fm.PlatformRecord, policies); err != nil || len(dc.Actions()) != 0 {
		t.Fatal("pre-mesh upgrade queried missing Linkerd APIs", err)
	}
	manifest, err := policyManifest([]unstructured.Unstructured{*old})
	if err != nil {
		t.Fatal(err)
	}
	releaseWithListener := &release.Release{Manifest: manifest}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := waitForReleaseHandoff(ctx, dc, releaseWithListener, ns, fm.PlatformRecord, policies); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("upgrade did not wait for listener", err)
	}
	old.SetLabels(map[string]string{catalog.OwnerLabel: catalog.Owner, fm.MigratedLabel: fm.PlatformRecord})
	old.SetAnnotations(map[string]string{"helm.sh/resource-policy": "keep"})
	dc = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, old)
	if err := waitForReleaseHandoff(t.Context(), dc, releaseWithListener, ns, fm.PlatformRecord, policies); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformUpgradePreservesEnrollment(t *testing.T) {
	legacy := &chart.Chart{Templates: []*chart.File{{Name: "templates/deploy/middleware_http_mesh.yaml"}}}
	manifest := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: tapr-middleware\nspec:\n  template:\n    metadata:\n      labels:\n        traffic.olares.io/tapr-http-mesh: required"
	for _, tc := range []struct {
		name string
		rev  *release.Release
		cm   *core.ConfigMap
		want string
		fail bool
	}{
		{"fresh", nil, nil, "prepare", false},
		{"running without mesh", &release.Release{Chart: legacy, Config: map[string]any{"taprHTTPMesh": "enabled"}}, nil, "", false},
		{"already enabled", &release.Release{Chart: legacy, Manifest: manifest, Config: map[string]any{"taprHTTPMesh": "enabled"}}, nil, "enabled", false},
		{"interrupted legacy prepare", &release.Release{Chart: legacy, Manifest: manifest, Config: map[string]any{"taprHTTPMesh": "prepare"}}, nil, "prepare", false},
		{"enrollment was lost", &release.Release{Manifest: manifest}, nil, "", true},
		{"resume controller rollout", &release.Release{Manifest: manifest}, &core.ConfigMap{Data: map[string]string{"phase": "prepare"}}, "prepare", false},
		{"invalid inventory", nil, &core.ConfigMap{Data: map[string]string{"phase": "unknown"}}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			phase, err := platformEnrollmentPhase(tc.rev, tc.cm)
			if phase != tc.want || (err != nil) != tc.fail {
				t.Fatalf("phase %q, error %v", phase, err)
			}
		})
	}
}

func TestPlatformControllerRequiresAnEnrollmentAwareWorkload(t *testing.T) {
	dir := t.TempDir()
	deploy := filepath.Join(dir, "templates", "deploy")
	if err := os.MkdirAll(deploy, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(deploy, "middleware_deploy.yaml")
	current := []byte(`{{- $phase := (lookup "v1" "ConfigMap" "os-platform" "olares-platform-policy").data.phase }}`)
	for _, tc := range []struct {
		template []byte
		want     bool
	}{
		{nil, false},
		{[]byte("kind: Deployment"), false},
		{[]byte("{{- $mesh := default \"\" .Values.taprHTTPMesh }}"), false},
		{current, true},
	} {
		if tc.template != nil {
			if err := os.WriteFile(path, tc.template, 0600); err != nil {
				t.Fatal(err)
			}
		}
		got, err := ControllerPlatformChart(dir)
		if err != nil || got != tc.want {
			t.Fatal("unexpected platform chart detection", got, err)
		}
	}
}

// Independent oracle for manifests shipped by the previous installer.
func renderLegacyFixture(rev *release.Release, template string) (string, bool, error) {
	for _, file := range rev.Chart.Templates {
		if path.Base(file.Name) != template {
			continue
		}
		policies := &chart.Chart{Metadata: rev.Chart.Metadata, Values: rev.Chart.Values, Templates: []*chart.File{file}}
		values, err := chartutil.ToRenderValues(policies, rev.Config, chartutil.ReleaseOptions{Name: rev.Name, Namespace: rev.Namespace, Revision: rev.Version, IsUpgrade: true}, nil)
		if err != nil {
			return "", true, err
		}
		files, err := engine.Render(policies, values)
		if err != nil {
			return "", true, err
		}
		return files[path.Join(policies.Name(), file.Name)], true, nil
	}
	return "", false, nil
}
