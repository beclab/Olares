package utils

import (
	"context"
	"fmt"
	"io"
	"path"
	"reflect"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/release"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

const frameworkRelease = "os-framework"

// ActivateAppServiceAPI uses the chart already prepared by this installer.
// An already strict release is verified in place and never downgraded.
func ActivateAppServiceAPI(ctx context.Context, config *rest.Config) error {
	cfg, _, err := InitConfig(config, frameworkRelease)
	if err != nil {
		return err
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	return finishAppServiceAPI(ctx, cfg, client, func() error { return waitForStrictAppService(ctx, client) })
}

func finishAppServiceAPI(ctx context.Context, cfg *action.Configuration, client dynamic.Interface, verify func() error) error {
	prepared, err := cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	api, ok := prepared.Config["appServiceAPI"].(map[string]any)
	if !ok {
		return fmt.Errorf("framework has no prepared app-service API settings")
	}
	if err := checkAppServiceAPIServer(ctx, client); err != nil {
		return err
	}
	manifest, err := appServicePolicyManifest(prepared)
	if err != nil {
		return err
	}
	if err := waitForFrameworkAppServiceRoutes(ctx, client, manifest); err != nil {
		return err
	}
	if prepared.Info.Status == release.StatusDeployed && api["strict"] == true {
		return verify()
	}
	renderer, err := newMeshOwnershipRenderer(ctx, cfg, frameworkRelease, frameworkRelease)
	if err != nil {
		return err
	}
	return activatePreparedFramework(ctx, cfg, prepared, renderer, verify)
}

func activatePreparedFramework(ctx context.Context, cfg *action.Configuration, prepared *release.Release, renderer postrender.PostRenderer, verify func() error) error {
	upgrade := action.NewUpgrade(cfg)
	upgrade.Namespace = frameworkRelease
	// Other framework workloads can be waiting for components installed later.
	// After applying the chart, verify only the strict app-service rollout below.
	upgrade.ReuseValues = true
	upgrade.Timeout = 5 * time.Minute
	upgrade.MaxHistory = 10
	upgrade.PostRenderer = renderer
	latest, err := cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	if latest.Version != prepared.Version || (latest.Info.Status != release.StatusDeployed && latest.Info.Status != release.StatusFailed) {
		return fmt.Errorf("framework changed during app-service policy preparation")
	}
	_, err = upgrade.RunWithContext(ctx, frameworkRelease, prepared.Chart, map[string]any{"appServiceAPI": map[string]any{"strict": true}})
	if err != nil {
		return fmt.Errorf("activate strict app-service API: %w", err)
	}
	return verify()
}

// The ownership renderer may omit matching controller-owned policies from
// release.Manifest. They still participate in readiness without changing owner.
func appServicePolicyManifest(rev *release.Release) (string, error) {
	for _, file := range rev.Chart.Templates {
		if path.Base(file.Name) != "appservice_api_mesh.yaml" {
			continue
		}
		policies := &chart.Chart{Metadata: rev.Chart.Metadata, Values: rev.Chart.Values, Templates: []*chart.File{file}}
		values, err := chartutil.ToRenderValues(policies, rev.Config, chartutil.ReleaseOptions{Name: rev.Name, Namespace: rev.Namespace, Revision: rev.Version, IsUpgrade: true}, nil)
		if err != nil {
			return "", err
		}
		files, err := engine.Render(policies, values)
		if err != nil {
			return "", err
		}
		return files[path.Join(policies.Name(), file.Name)], nil
	}
	return "", fmt.Errorf("prepared framework has no app-service policy template")
}

// Compare the release's actual route inventory with live Linkerd resources.
// List each kind once per poll so large tenant inventories do not incur a
// separate discovery round trip for every route and identity.
func waitForFrameworkAppServiceRoutes(ctx context.Context, client dynamic.Interface, manifest string) error {
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	routes := map[string]string{}
	groups := map[string]schema.GroupVersionResource{
		"HTTPRoute":             {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"},
		"AuthorizationPolicy":   {Group: "policy.linkerd.io", Version: "v1alpha1", Resource: "authorizationpolicies"},
		"MeshTLSAuthentication": {Group: "policy.linkerd.io", Version: "v1alpha1", Resource: "meshtlsauthentications"},
	}
	expected := map[string]map[string]*unstructured.Unstructured{}
	for kind := range groups {
		expected[kind] = map[string]*unstructured.Unstructured{}
	}
	for {
		var obj unstructured.Unstructured
		err := decoder.Decode(&obj)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		kind := obj.GetKind()
		if _, ok := groups[kind]; !ok || obj.GetNamespace() != frameworkRelease {
			continue
		}
		expected[kind][obj.GetName()] = &obj
		if kind == "HTTPRoute" {
			parents, _, _ := unstructured.NestedSlice(obj.Object, "spec", "parentRefs")
			for _, raw := range parents {
				parent, _ := raw.(map[string]any)
				if name, _ := parent["name"].(string); parent["group"] == "policy.linkerd.io" && parent["kind"] == "Server" && name != "" {
					routes[obj.GetName()] = name
				}
			}
		}
	}
	if routes["market-status-version"] != "app-service-api" {
		return fmt.Errorf("missing app-service status route")
	}
	for name := range routes {
		for _, kind := range []string{"HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
			if expected[kind][name] == nil {
				return fmt.Errorf("framework is missing %s/%s", kind, name)
			}
		}
	}
	pending := ""
	err := wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		for kind, resource := range groups {
			if len(expected[kind]) == 0 {
				continue
			}
			list, err := client.Resource(resource).Namespace(frameworkRelease).List(ctx, metav1.ListOptions{})
			if err != nil {
				return false, err
			}
			found := map[string]bool{}
			for i := range list.Items {
				obj := &list.Items[i]
				name := obj.GetName()
				if expected[kind][name] == nil || obj.GetDeletionTimestamp() != nil {
					continue
				}
				if kind == "HTTPRoute" {
					wantRules, _, _ := unstructured.NestedSlice(expected[kind][name].Object, "spec", "rules")
					liveRules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
					found[name] = launcherRouteAccepted(obj, routes[name]) && reflect.DeepEqual(wantRules, liveRules)
				} else {
					found[name] = reflect.DeepEqual(expected[kind][name].Object["spec"], obj.Object["spec"])
				}
			}
			for name := range expected[kind] {
				if !found[name] {
					pending = kind + "/" + name
					return false, nil
				}
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for framework app-service policy %s: %w", pending, err)
	}
	return nil
}

func waitForStrictAppService(ctx context.Context, client dynamic.Interface) error {
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		obj, err := client.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}).Namespace(frameworkRelease).Get(ctx, "app-service", metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		labels, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "template", "metadata", "labels")
		generation, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
		n, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		if obj.GetDeletionTimestamp() != nil || generation != obj.GetGeneration() || n < 1 || labels["traffic.olares.io/app-service-api-mtls"] != "required" {
			return false, nil
		}
		for _, key := range []string{"replicas", "readyReplicas", "updatedReplicas"} {
			count, _, _ := unstructured.NestedInt64(obj.Object, "status", key)
			if count != n {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for strict app-service replicas: %w", err)
	}
	return nil
}
