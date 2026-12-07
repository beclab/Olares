package utils

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	core "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func refreshFrameworkWorkloads(ctx context.Context, cfg *action.Configuration, current *release.Release) error {
	renderer, err := newMeshOwnershipRenderer(ctx, cfg, frameworkRelease, frameworkRelease)
	if err != nil {
		return err
	}
	return updatePreparedFramework(ctx, cfg, current, renderer, nil)
}

func advanceControllerFramework(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, expected, next string) (fm.Framework, error) {
	cm, err := readInventory(ctx, kube, frameworkRelease, fm.FrameworkRecord)
	if err != nil {
		return fm.Framework{}, err
	}
	state, err := readFramework(cm)
	if err != nil {
		return state, err
	}
	if state.Phase == expected {
		state.Phase = next
		if next == fm.PreparedMarket {
			for i := range state.Tenants {
				state.Tenants[i].MarketReader = true
			}
		}
		data, err := encodeInventory(state)
		if err != nil {
			return state, err
		}
		if err := saveInventory(ctx, kube, frameworkRelease, fm.FrameworkRecord, cm, data); err != nil {
			return state, err
		}
	}
	objs, err := state.Objects()
	if err != nil {
		return state, err
	}
	return state, waitControllerObjects(ctx, dc, frameworkRelease, fm.FrameworkRecord, objs)
}

func finishControllerAPI(ctx context.Context, config *rest.Config, cfg *action.Configuration, current *release.Release, dc dynamic.Interface) error {
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	state, err := advanceControllerFramework(ctx, kube, dc, "", "")
	if err != nil {
		return err
	}
	verifyRoutes := func(state fm.Framework) error {
		objs, err := state.AppObjects()
		if err != nil {
			return err
		}
		manifest, err := policyManifest(objs)
		if err != nil {
			return err
		}
		return waitForFrameworkAppServiceRoutes(ctx, dc, manifest)
	}
	if err := checkAppServiceAPIServer(ctx, dc); err != nil {
		return err
	}
	if err := verifyRoutes(state); err != nil {
		return err
	}
	if state.Phase == fm.Prepared || state.Phase == fm.LegacyPreparedMarket {
		next := fm.StrictAPI
		if state.Phase == fm.LegacyPreparedMarket {
			next = fm.PreparedMarket
		}
		state, err = advanceControllerFramework(ctx, kube, dc, state.Phase, next)
		if err != nil {
			return err
		}
		if err := verifyRoutes(state); err != nil {
			return err
		}
	}
	if current.Info.Status != release.StatusDeployed || !manifestWorkloadEnrolled(current.Manifest, "StatefulSet", "app-service", "traffic.olares.io/app-service-api-mtls") {
		if err := refreshFrameworkWorkloads(ctx, cfg, current); err != nil {
			return err
		}
	}
	return waitForStrictAppService(ctx, dc)
}

func finishControllerMarket(ctx context.Context, cfg *action.Configuration, kube kubernetes.Interface, dc dynamic.Interface, checks marketCutoverChecks) error {
	current, err := cfg.Releases.Last(frameworkRelease)
	if err != nil {
		return err
	}
	if err := checks.appService(); err != nil {
		return err
	}
	state, err := advanceControllerFramework(ctx, kube, dc, fm.StrictAPI, fm.PreparedMarket)
	if err != nil {
		return err
	}
	if state.Phase != fm.PreparedMarket && state.Phase != fm.StrictMarket {
		return fmt.Errorf("Market cannot enroll at framework phase %s", state.Phase)
	}
	market, err := state.MarketObjects()
	if err != nil {
		return err
	}
	manifest, err := policyManifest(market)
	if err != nil {
		return err
	}
	if err := checks.policies(manifest); err != nil {
		return err
	}
	api, err := state.AppObjects()
	if err != nil {
		return err
	}
	manifest, err = policyManifest(api)
	if err != nil {
		return err
	}
	if err := checks.appServiceRoutes(manifest); err != nil {
		return err
	}
	if state.Phase != fm.StrictMarket {
		if _, err := advanceControllerFramework(ctx, kube, dc, fm.PreparedMarket, fm.StrictMarket); err != nil {
			return err
		}
	}
	if current.Info.Status != release.StatusDeployed || !manifestWorkloadEnrolled(current.Manifest, "Deployment", "market-deployment", "traffic.olares.io/market-backend-mtls") {
		if err := refreshFrameworkWorkloads(ctx, cfg, current); err != nil {
			return err
		}
	}
	if err := checks.market(); err != nil {
		return err
	}
	return checks.lifecycle()
}

func ControllerPlatformChart(dir string) (bool, error) {
	template, err := os.ReadFile(filepath.Join(dir, "templates", "deploy", "middleware_deploy.yaml"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Older plain charts also lack the retired policy template. Only a
	// workload that actually consumes controller enrollment can be staged.
	return bytes.Contains(template, []byte(`lookup "v1" "ConfigMap" "os-platform" "`+fm.PlatformRecord+`"`)), nil
}

func PreparePlatformController(ctx context.Context, config *rest.Config, cfg *action.Configuration, enable bool) (bool, error) {
	const ns = "os-platform"
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return false, err
	}
	dc, err := dynamic.NewForConfig(config)
	if err != nil {
		return false, err
	}
	current, err := cfg.Releases.Deployed(ns)
	if err != nil && !errors.Is(err, driver.ErrNoDeployedReleases) && !errors.Is(err, driver.ErrReleaseNotFound) {
		return false, err
	}
	cm, err := readInventory(ctx, kube, ns, fm.PlatformRecord)
	if err != nil {
		return false, err
	}
	phase, err := platformEnrollmentPhase(current, cm)
	if err != nil || phase == "" {
		return false, err
	}
	if err := ensurePolicyRole(ctx, kube, ns); err != nil {
		return false, err
	}
	retired, err := tenantProxyRetired(ctx, kube)
	if err != nil {
		return false, err
	}
	objects := fm.TAPRObjects(retired)
	// Stage the policies while the workload is still on its previous phase.
	if err := saveInventory(ctx, kube, ns, fm.PlatformRecord, cm, map[string]string{"phase": phase}); err != nil {
		return false, err
	}
	if !enable {
		return true, waitForReleaseHandoff(ctx, dc, current, ns, fm.PlatformRecord, objects)
	}
	if err := waitControllerObjects(ctx, dc, ns, fm.PlatformRecord, objects); err != nil {
		return false, err
	}
	if phase != "enabled" {
		cm, err := readInventory(ctx, kube, ns, fm.PlatformRecord)
		if err != nil {
			return false, err
		}
		if cm == nil || cm.Data["phase"] != phase {
			return false, fmt.Errorf("TAPR inventory changed during activation")
		}
		if err := saveInventory(ctx, kube, ns, fm.PlatformRecord, cm, map[string]string{"phase": "enabled"}); err != nil {
			return false, err
		}
	}
	return true, nil
}

func platformEnrollmentPhase(current *release.Release, cm *core.ConfigMap) (string, error) {
	if cm != nil {
		switch cm.Data["phase"] {
		case "enabled", "prepare":
			return cm.Data["phase"], nil
		default:
			return "", fmt.Errorf("unexpected TAPR enrollment phase")
		}
	}
	if current == nil {
		return "prepare", nil
	}
	if !manifestWorkloadEnrolled(current.Manifest, "Deployment", "tapr-middleware", "traffic.olares.io/tapr-http-mesh") {
		return "", nil
	}
	if releaseHasTemplate(current, "middleware_http_mesh.yaml") {
		switch current.Config["taprHTTPMesh"] {
		case "prepare":
			return "prepare", nil
		case "enabled":
			return "enabled", nil
		}
	}
	return "", fmt.Errorf("enrolled TAPR workload lacks its policy inventory")
}
