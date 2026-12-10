package utils

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/release"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	syaml "sigs.k8s.io/yaml"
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
	current, err := cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	if releaseHasTemplate(current, "appservice_api_guard.yaml") {
		return finishControllerAPI(ctx, config, cfg, current, client)
	}
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	return finishAppServiceAPI(ctx, cfg, observation.Reviewer(kube), func() error { return waitForStrictAppService(ctx, client) })
}

func finishAppServiceAPI(ctx context.Context, cfg *action.Configuration, review observation.ReviewFunc, verify func() error) error {
	prepared, err := cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	api, ok := prepared.Config["appServiceAPI"].(map[string]any)
	if !ok {
		return fmt.Errorf("framework has no prepared app-service API settings")
	}
	if _, err := review(ctx, observation.Review{Check: "server"}); err != nil {
		return err
	}
	manifest, err := appServicePolicyManifest(prepared)
	if err != nil {
		return err
	}
	if err := waitForFrameworkAppServiceRoutes(ctx, review, manifest); err != nil {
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
	if err := updatePreparedFramework(ctx, cfg, prepared, renderer, map[string]any{"appServiceAPI": map[string]any{"strict": true}}); err != nil {
		return fmt.Errorf("activate strict app-service API: %w", err)
	}
	return verify()
}

func updatePreparedFramework(ctx context.Context, cfg *action.Configuration, prepared *release.Release, renderer postrender.PostRenderer, values map[string]any) error {
	upgrade := action.NewUpgrade(cfg)
	upgrade.Namespace = frameworkRelease
	// Other framework workloads can be waiting for components installed later.
	// Each caller verifies its own rollout after applying the chart.
	upgrade.ReuseValues = true
	upgrade.Timeout = 5 * time.Minute
	upgrade.MaxHistory = 10
	check := func() error {
		latest, err := cfg.Releases.Last(frameworkRelease)
		if err != nil {
			return err
		}
		if latest.Version != prepared.Version || latest.Info.Status != prepared.Info.Status ||
			(latest.Info.Status != release.StatusDeployed && latest.Info.Status != release.StatusFailed) {
			return fmt.Errorf("framework release changed during policy preparation")
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	upgrade.PostRenderer = frameworkRevisionRenderer{delegate: renderer, check: check}
	_, err := upgrade.RunWithContext(ctx, frameworkRelease, prepared.Chart, values)
	return err
}

type frameworkRevisionRenderer struct {
	delegate postrender.PostRenderer
	check    func() error
}

func (r frameworkRevisionRenderer) Run(manifests *bytes.Buffer) (*bytes.Buffer, error) {
	if r.delegate != nil {
		var err error
		manifests, err = r.delegate.Run(manifests)
		if err != nil {
			return nil, err
		}
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	return manifests, nil
}

// The ownership renderer may omit matching controller-owned policies from
// release.Manifest. They still participate in readiness without changing owner.
func appServicePolicyManifest(rev *release.Release) (string, error) {
	manifest, found, err := frameworkPolicyInventory(rev, "appservice_api_mesh.yaml")
	if err == nil && !found {
		return "", fmt.Errorf("prepared framework has no app-service policy template")
	}
	return manifest, err
}

// The activation gate compares against the controller's expected inventory. Older
// chart variants are read from the stored release without executing chart code.
func frameworkPolicyInventory(rev *release.Release, fileName string) (string, bool, error) {
	if rev == nil || rev.Chart == nil {
		return "", false, nil
	}
	for _, file := range rev.Chart.Templates {
		if path.Base(file.Name) != fileName {
			continue
		}
		marker := "market-cluster-apps"
		if fileName == marketPolicyTemplate {
			marker = "market-chart-read"
		}
		if !bytes.Contains(file.Data, []byte(marker)) {
			// A historical release can contain a smaller route inventory.
			tag := "# Source: " + rev.Chart.Name() + "/" + file.Name
			var out strings.Builder
			for _, doc := range strings.Split(rev.Manifest, "\n---") {
				doc = strings.TrimPrefix(strings.TrimSpace(doc), "---\n")
				if strings.HasPrefix(doc, tag+"\n") {
					out.WriteString("---\n" + doc + "\n")
				}
			}
			return out.String(), true, nil
		}
		if rev.Namespace != frameworkRelease {
			return "", true, fmt.Errorf("framework policy requires os-framework")
		}
		values, err := chartutil.CoalesceValues(rev.Chart, rev.Config)
		if err != nil {
			return "", true, err
		}
		state, err := fm.ImportFramework(values["appServiceAPI"], values["marketBackendMTLS"])
		if err != nil {
			return "", true, err
		}
		var objects []unstructured.Unstructured
		switch fileName {
		case marketPolicyTemplate:
			objects, err = state.MarketObjects()
		case "appservice_api_mesh.yaml":
			objects, err = state.AppObjects()
		default:
			return "", true, fmt.Errorf("unknown framework policy %q", fileName)
		}
		if err != nil {
			return "", true, err
		}
		var out bytes.Buffer
		for i := range objects {
			raw, err := syaml.Marshal(objects[i].Object)
			if err != nil {
				return "", true, err
			}
			out.WriteString("---\n")
			out.Write(raw)
		}
		return out.String(), true, nil
	}
	return "", false, nil
}

// Compare the release's actual route inventory with live Linkerd resources.
// List each kind once per poll so large tenant inventories do not incur a
// separate discovery round trip for every route and identity.
func waitForFrameworkAppServiceRoutes(ctx context.Context, review observation.ReviewFunc, manifest string) error {
	return waitForFrameworkPolicy(ctx, review, manifest, "market-status-version", "app-service-api", false)
}

func waitForFrameworkPolicy(ctx context.Context, review observation.ReviewFunc, manifest, routeName, serverName string, includeTransport bool) error {
	var objects []unstructured.Unstructured
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	for {
		var o unstructured.Unstructured
		err := decoder.Decode(&o)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		objects = append(objects, o)
	}
	_, err := review(ctx, observation.Review{Check: "framework", Objects: objects, Route: routeName, Server: serverName, Transport: includeTransport})
	return err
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
