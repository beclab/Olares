package appinstaller

import (
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"k8s.io/klog/v2"
)

func (h *HelmOps) ApplyEnv() error {
	release, err := h.status()
	if err != nil {
		klog.Errorf("get release status failed %v", err)
		return err
	}

	values := make(map[string]interface{})
	if err := h.AddEnvironmentVariables(values, true); err != nil {
		klog.Errorf("Failed to add environment variables: %v", err)
		return err
	}

	err = helm.UpgradeReleaseCharts(h.ctx, h.actionConfig,
		h.app.AppName, h.app.Namespace, release.Chart, values)
	if err != nil {
		klog.Errorf("Failed to apply env to chart name=%s err=%v", h.app.AppName, err)
		return err
	}

	if err = h.AddApplicationLabelsToDeployment(); err != nil {
		return err
	}
	if h.app.Type == appv1alpha1.Middleware.String() {
		return nil
	}
	if h.options.SkipWaitForStartUp {
		// App was Stopped (release scaled to zero); the env upgrade keeps it at
		// zero replicas, so there are no pods to wait for.
		klog.Infof("App %s applyenv with skipWaitForStartUp, not waiting for pods", h.app.AppName)
		return nil
	}
	ok, err := h.WaitForStartUp()
	if !ok {
		klog.Errorf("Failed to wait for app %s startup err=%v", h.app.AppName, err)
		return StartUpFailed(h.app.AppName, err)
	}
	klog.Infof("App %s applyenv successfully", h.app.AppName)
	return nil
}

// StartUpFailed is the error for an operation whose pods did not start.
// WaitForStartUp's own error says why (a pod-health signal such as
// CrashLoopBackOff, an image that cannot be pulled, an unschedulable pod),
// and it becomes the AM status message the user sees, so keep it.
func StartUpFailed(app string, err error) error {
	if err == nil {
		return fmt.Errorf("app %s failed to start up", app)
	}
	return fmt.Errorf("app %s failed to start up: %w", app, err)
}
