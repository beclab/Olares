package utils

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/release"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const marketPolicyTemplate = "market_backend_mesh.yaml"

// ActivateMarketBackend completes the framework-owned Market rollout after the
// app-service API has enrolled. Older bundles and non-strict app-service upgrades
// retain their existing posture.
func ActivateMarketBackend(ctx context.Context, config *rest.Config) error {
	cfg, _, err := InitConfig(config, frameworkRelease)
	if err != nil {
		return err
	}
	policy, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	checks := marketCutoverChecks{
		appService: func() error {
			if _, err := observation.Decide(ctx, kube, observation.Review{Check: "server"}); err != nil {
				return err
			}
			return waitForStrictAppService(ctx, policy)
		},
		policies: func(manifest string) error {
			return waitForFrameworkPolicy(ctx, observation.Reviewer(kube), manifest, "market-chart-read", "market-chart-repository", true)
		},
		market: func() error {
			if err := wait.PollUntilContextTimeout(ctx, time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
				return marketMeshRolloutReady(ctx, kube)
			}); err != nil {
				return fmt.Errorf("wait for strict Market replicas: %w", err)
			}
			return nil
		},
		appServiceRoutes: func(manifest string) error {
			return waitForFrameworkPolicy(ctx, observation.Reviewer(kube), manifest, "market-cluster-apps", "app-service-api", true)
		},
		lifecycle: func() error { return waitReleaseCheck(ctx, kube, "market-lifecycle", "") },
	}
	rev, err := cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	if releaseHasTemplate(rev, "appservice_api_guard.yaml") {
		checks.appService = func() error { return waitForStrictAppService(ctx, policy) }
		return finishControllerMarket(ctx, cfg, kube, checks)
	}
	return finishMarketBackend(cfg, checks, func(current *release.Release, values map[string]any) error {
		renderer, err := newMeshOwnershipRenderer(ctx, cfg, frameworkRelease, frameworkRelease)
		if err != nil {
			return err
		}
		return updatePreparedFramework(ctx, cfg, current, renderer, values)
	})
}

type marketCutoverChecks struct {
	appService       func() error
	policies         func(string) error
	market           func() error
	appServiceRoutes func(string) error
	lifecycle        func() error
}

func finishMarketBackend(cfg *action.Configuration, checks marketCutoverChecks, upgrade func(*release.Release, map[string]any) error) error {
	current, err := cfg.Releases.Deployed(frameworkRelease)
	if err != nil {
		return err
	}
	api, _ := current.Config["appServiceAPI"].(map[string]any)
	if api["strict"] != true {
		return nil
	}
	manifest, supported, err := frameworkPolicyInventory(current, marketPolicyTemplate)
	if err != nil || !supported {
		return err
	}
	market, _ := current.Config["marketBackendMTLS"].(map[string]any)
	needsPreparation := market["prepare"] != true
	prepared := *current
	if needsPreparation {
		if market == nil {
			market = map[string]any{}
		} else {
			market = maps.Clone(market)
		}
		// Keep existing static ownership on later upgrades. The tenant
		// reconciler enrolls users added after this first preparation.
		market["tenants"] = api["tenants"]
		market["prepare"] = true
		prepared.Config = maps.Clone(current.Config)
		prepared.Config["marketBackendMTLS"] = market
	}
	bootstrap, err := appServicePolicyManifest(&prepared)
	if err != nil {
		return err
	}
	// Older bundles can contain the Market template without the corresponding
	// App Service read grants. Detect the paired policy before touching Helm.
	if !strings.Contains(bootstrap, "\n  name: market-cluster-apps\n") {
		return nil
	}
	latest, err := cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	if latest.Info.Status.IsPending() {
		return fmt.Errorf("framework revision %d is %s during Market rollout", latest.Version, latest.Info.Status)
	}
	if err := checks.appService(); err != nil {
		return err
	}
	advance := func(values map[string]any) error {
		latest, err := cfg.Releases.Last(frameworkRelease)
		if err != nil {
			return err
		}
		if latest.Version != current.Version && !marketRevisionCanRetry(current, latest, values) {
			return fmt.Errorf("framework revision %d is %s during Market rollout", latest.Version, latest.Info.Status)
		}
		expected := marketStageConfig(current.Config, values)
		if err := upgrade(latest, values); err != nil {
			return err
		}
		applied, err := cfg.Releases.Deployed(frameworkRelease)
		if err != nil {
			return err
		}
		if applied.Version != latest.Version+1 || !reflect.DeepEqual(applied.Config, expected) {
			return fmt.Errorf("framework changed while applying the Market rollout stage")
		}
		current = applied
		return nil
	}
	if needsPreparation {
		if err := advance(map[string]any{
			"marketBackendMTLS": market,
		}); err != nil {
			return fmt.Errorf("prepare Market mesh policy: %w", err)
		}
		manifest, _, err = frameworkPolicyInventory(current, marketPolicyTemplate)
		if err != nil {
			return err
		}
		market, _ = current.Config["marketBackendMTLS"].(map[string]any)
		bootstrap, err = appServicePolicyManifest(current)
		if err != nil {
			return err
		}
	}
	if err := checks.policies(manifest); err != nil {
		return fmt.Errorf("verify Market mesh policy: %w", err)
	}
	if err := checks.appServiceRoutes(bootstrap); err != nil {
		return fmt.Errorf("verify App Service routes required by Market: %w", err)
	}
	if market["activate"] != true {
		if err := advance(map[string]any{"marketBackendMTLS": map[string]any{"activate": true}}); err != nil {
			return fmt.Errorf("activate strict Market: %w", err)
		}
	}
	if err := checks.market(); err != nil {
		return err
	}
	if err := checks.lifecycle(); err != nil {
		return err
	}
	latest, err = cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	if latest.Version != current.Version || latest.Info.Status != release.StatusDeployed {
		return fmt.Errorf("framework changed during Market rollout verification")
	}
	return nil
}

func marketRevisionCanRetry(deployed, latest *release.Release, patch map[string]any) bool {
	// A failed revision may have partially written resources. Retry only the
	// exact failed Market stage on the same chart, retaining other revisions.
	return latest.Version == deployed.Version+1 && latest.Info.Status == release.StatusFailed &&
		reflect.DeepEqual(latest.Chart, deployed.Chart) &&
		reflect.DeepEqual(latest.Config, marketStageConfig(deployed.Config, patch))
}

func marketStageConfig(current, patch map[string]any) map[string]any {
	values := maps.Clone(patch)
	for key, value := range values {
		if section, ok := value.(map[string]any); ok {
			values[key] = maps.Clone(section)
		}
	}
	return chartutil.CoalesceTables(values, current)
}

func marketMeshRolloutReady(ctx context.Context, kube kubernetes.Interface) (bool, error) {
	deploy, err := kube.AppsV1().Deployments(frameworkRelease).Get(ctx, "market-deployment", metav1.GetOptions{})
	if kubeerrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	const cohort = "traffic.olares.io/market-backend-mtls"
	const inbound = "config.linkerd.io/default-inbound-policy"
	if deploy.DeletionTimestamp != nil || deploy.Spec.Template.Labels[cohort] != "required" ||
		deploy.Spec.Template.Annotations[inbound] != "deny" || deploy.Spec.Template.Spec.ServiceAccountName != "market-sa" ||
		deploy.Spec.Replicas == nil || *deploy.Spec.Replicas < 1 || deploy.Generation != deploy.Status.ObservedGeneration {
		return false, nil
	}
	replicas := *deploy.Spec.Replicas
	if deploy.Status.Replicas != replicas || deploy.Status.UpdatedReplicas != replicas ||
		deploy.Status.ReadyReplicas != replicas || deploy.Status.AvailableReplicas != replicas {
		return false, nil
	}
	pods, err := kube.CoreV1().Pods(frameworkRelease).List(ctx, metav1.ListOptions{LabelSelector: "app=appstore"})
	if err != nil || len(pods.Items) != int(replicas) {
		return false, err
	}
	for _, pod := range pods.Items {
		if pod.Labels[cohort] != "required" || pod.Spec.ServiceAccountName != "market-sa" ||
			pod.Annotations[inbound] != "deny" || !readyNativeLinkerdProxy(pod) ||
			pod.Annotations["config.linkerd.io/skip-inbound-ports"] != "" ||
			pod.Annotations["config.linkerd.io/skip-outbound-ports"] != "" ||
			pod.Annotations["config.linkerd.io/skip-subnets"] != "" {
			return false, nil
		}
	}
	return true, nil
}
