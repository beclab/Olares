package appinstaller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/tapr"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"

	"github.com/emicklei/go-restful/v3"
	"github.com/go-resty/resty/v2"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/storage/driver"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilwait "k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

// waitForPodsDeletedTimeout caps how long uninstall waits for pods owned by
// the release to terminate before proceeding with host-path cleanup.
const waitForPodsDeletedTimeout = 30 * time.Minute

// UninstallAll do a uninstall operation for release.
func (h *HelmOps) UninstallAll() error {
	client, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}
	appName := fmt.Sprintf("%s-%s", h.app.Namespace, h.app.AppName)
	appmgr, err := h.client.AppClient.AppV1alpha1().ApplicationManagers().Get(h.ctx, appName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	deleteData := appmgr.Annotations["bytetrade.io/delete-data"] == "true"

	appCacheDirs, appDataDirs, err := apputils.TryToGetAppdataDirFromDeployment(h.ctx, h.app.Namespace, h.app.AppName, h.app.OwnerName, deleteData)
	if err != nil {
		klog.Warningf("get app %s cache dir failed %v", h.app.AppName, err)
	}

	err = h.Uninstall_(client, h.actionConfig, h.app.Namespace, h.app.AppName)
	if err != nil {
		klog.Errorf("Failed to uninstall app %s err=%v", h.app.AppName, err)
		return err
	}

	h.ClearMiddlewareRequests(fmt.Sprintf("%s-%s", "user-system", h.app.OwnerName))

	// Host-path cache/data is shared with pod mounts; wait for the release's
	// pods to fully terminate before deleting their backing directories.
	if len(appCacheDirs) > 0 || (deleteData && len(appDataDirs) > 0) {
		if err := h.WaitForPodsDeleted(client, h.app.Namespace); err != nil {
			err = fmt.Errorf("wait for pods in namespace %s to be deleted failed, proceeding with cleanup: %v", h.app.Namespace, err)
			return err
		}
	}

	err = h.ClearCache(client, appCacheDirs)
	if err != nil {
		klog.Errorf("Failed to clear app cache dirs %v err=%v", appCacheDirs, err)
	}
	if deleteData {
		// Non-fatal: the release is already gone, so a failed data wipe must
		// not block namespace teardown.
		if err := h.ClearData(client, appDataDirs); err != nil {
			klog.Errorf("Failed to clear app data dirs %v err=%v", appDataDirs, err)
		}
	}

	err = h.DeleteNamespace(client, h.app.Namespace)
	if err != nil {
		klog.Errorf("Failed to delete namespace %s err=%v", h.app.Namespace, err)
		return err
	}

	return nil
}

func (h *HelmOps) Uninstall_(client kubernetes.Interface, actionConfig *action.Configuration,
	namespace, releaseName string) error {
	if !apputils.IsProtectedNamespace(namespace) {
		pvcs, err := client.CoreV1().PersistentVolumeClaims(namespace).List(h.ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, pvc := range pvcs.Items {
			err = client.CoreV1().PersistentVolumeClaims(pvc.Namespace).Delete(h.ctx, pvc.Name, metav1.DeleteOptions{})
			if err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}

	err := helm.UninstallCharts(actionConfig, releaseName)
	if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
		klog.Errorf("failed to uninstall app %s, err=%v", releaseName, err)
		return err
	}

	h.app.Permission = ParseAppPermission(h.app.Permission)
	var perm []appcfg.ProviderPermission
	for _, p := range h.app.Permission {
		if t, ok := p.([]appcfg.ProviderPermission); ok {
			perm = append(perm, t...)
		}
	}

	permCfg, err := apputils.ProviderPermissionsConvertor(perm).ToPermissionCfg(h.ctx, h.app.OwnerName, h.options.MarketSource)
	if err != nil {
		klog.Errorf("Failed to convert app permissions for %s: %v", h.app.AppName, err)
		return err
	}

	err = h.unregisterAppPerm(h.app.ServiceAccountName, h.app.OwnerName, permCfg)
	if err != nil {
		klog.Warningf("Failed to unregister app err=%v", err)
	}

	err = h.RegisterOrUnregisterAppProvider(Unregister)
	if err != nil {
		klog.Warningf("Failed to unregister app provider err=%v", err)
	}

	// Also covers the install-failure path, which tears down through the same
	// call, so a grant minted for an install that never finished is revoked
	// instead of outliving it.
	if namespace == h.app.Namespace && releaseName == h.app.AppName {
		if err := h.ReleaseOlaresCLICredential(); err != nil {
			return err
		}
		return h.setUserDirectoryPermission(client, false)
	}
	return nil
}

// WaitForPodsDeleted blocks until no pods remain in the given namespace, up to
// waitForPodsDeletedTimeout. It is intended to be called after the helm
// release has been uninstalled and before any destructive host-path cleanup
// (e.g. ClearCache / ClearData), so that pods still holding host-path volumes
// have a chance to terminate gracefully.
//
// Protected (system) namespaces are skipped because they are never torn down
// during app uninstall. A missing namespace counts as success. Any other list
// error aborts the wait immediately and is returned to the caller, since
// further polling can't make progress; the caller decides how to handle it.
func (h *HelmOps) WaitForPodsDeleted(client kubernetes.Interface, namespace string) error {
	if apputils.IsProtectedNamespace(namespace) {
		return nil
	}

	klog.Infof("waiting for all pods in namespace %s to be deleted before cleanup", namespace)
	return utilwait.PollImmediate(2*time.Second, waitForPodsDeletedTimeout, func() (bool, error) {
		pods, err := client.CoreV1().Pods(namespace).List(h.ctx, metav1.ListOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			return false, err
		}
		if len(pods.Items) == 0 {
			return true, nil
		}
		klog.V(2).Infof("%d pod(s) still terminating in namespace %s", len(pods.Items), namespace)
		return false, nil
	})
}

// ClearCache asks Files to delete the app cache dirs on every node. Failures
// never block uninstall; nodes still failing after retries are logged and
// recorded as a Warning event on the ApplicationManager.
func (h *HelmOps) ClearCache(client kubernetes.Interface, appCacheDirs []string) error {
	if len(appCacheDirs) == 0 {
		return nil
	}
	klog.Infof("clear app cache dirs: %v", appCacheDirs)

	err := cacheDeleterFactory().Delete(h.ctx, h.app.OwnerName, appCacheDirs)
	if err == nil {
		return nil
	}
	klog.Errorf("app cache not fully cleared app=%s owner=%s dirs=%v: %v", h.app.AppName, h.app.OwnerName, appCacheDirs, err)
	h.recordCacheClearFailure(client, err)
	return nil
}

// recordCacheClearFailure leaves a Warning event on the (cluster-scoped)
// ApplicationManager so leftover cache is visible after uninstall.
func (h *HelmOps) recordCacheClearFailure(client kubernetes.Interface, cause error) {
	amName := fmt.Sprintf("%s-%s", h.app.Namespace, h.app.AppName)
	ref := corev1.ObjectReference{
		Kind:       "ApplicationManager",
		APIVersion: "app.bytetrade.io/v1alpha1",
		Name:       amName,
	}
	if h.client != nil && h.client.AppClient != nil {
		if am, err := h.client.AppClient.AppV1alpha1().ApplicationManagers().Get(h.ctx, amName, metav1.GetOptions{}); err == nil {
			ref.UID = am.UID
		}
	}
	now := metav1.Now()
	ev := &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: amName + "-cache-",
			Namespace:    metav1.NamespaceDefault,
		},
		InvolvedObject: ref,
		Reason:         "AppCacheClearFailed",
		Message:        fmt.Sprintf("app cache dirs not cleared, left on disk: %v", cause),
		Type:           corev1.EventTypeWarning,
		Source:         corev1.EventSource{Component: "app-service"},
		FirstTimestamp: now,
		LastTimestamp:  now,
		Count:          1,
	}
	if _, err := client.CoreV1().Events(metav1.NamespaceDefault).Create(h.ctx, ev, metav1.CreateOptions{}); err != nil {
		klog.Warningf("failed to record cache clear event am=%s err=%v", amName, err)
	}
}

func (h *HelmOps) ClearData(client kubernetes.Interface, appDataDirs []string) error {
	if len(appDataDirs) > 0 {
		klog.Infof("clear app data dirs: %v", appDataDirs)

		c := resty.New().SetTimeout(2 * time.Second).
			SetAuthToken(h.token)

		formattedAppDataDirs := apputils.FormatCacheDirs(appDataDirs)

		URL := constants.AppDataDirURL
		c.SetHeader("X-Bfl-User", h.app.OwnerName)
		res, e := c.R().SetBody(map[string]interface{}{
			"dirents": formattedAppDataDirs,
		}).Delete(URL)
		if e != nil {
			klog.Errorf("Failed to delete data dir err=%v", e)
			return nil
		}
		if res.StatusCode() != http.StatusOK {
			klog.Infof("delete app data failed with: %v", res.String())
		}
	}

	return nil
}

func (h *HelmOps) ClearMiddlewareRequests(middlewareNamespace string) {
	// delete middleware requests crd
	for _, mt := range middlewareTypes {
		name := fmt.Sprintf("%s-%s", h.app.AppName, mt)
		err := tapr.DeleteMiddlewareRequest(h.ctx, h.kubeConfig, middlewareNamespace, name)
		if err != nil && !apierrors.IsNotFound(err) {
			klog.Errorf("Failed to delete middleware request namespace=%s name=%s err=%v", middlewareNamespace, name, err)
		}
	}
}

func (h *HelmOps) DeleteNamespace(client kubernetes.Interface, namespace string) error {
	if !apputils.IsProtectedNamespace(namespace) {
		klog.Infof("deleting namespace %s", namespace)
		err := client.CoreV1().Namespaces().Delete(h.ctx, namespace, metav1.DeleteOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	return nil
}

func (h *HelmOps) unregisterAppPerm(sa *string, ownerName string, perm []appcfg.PermissionCfg) error {
	requires := make([]appcfg.PermissionRequire, 0, len(perm))
	for _, p := range perm {
		requires = append(requires, appcfg.PermissionRequire{
			ProviderName:      p.ProviderName,
			ProviderNamespace: appcfg.ProviderPermissionNamespace(p.ProviderPermission, ownerName),
			ServiceAccount:    sa,
			ProviderAppName:   p.AppName,
			ProviderDomain:    p.Domain,
		})
	}

	register := appcfg.PermissionRegister{
		App:   h.app.AppName,
		AppID: h.app.AppID,
		Perm:  requires,
	}

	url := fmt.Sprintf("http://%s/permission/v2alpha1/unregister", h.systemServerHost())
	client := resty.New()

	resp, err := client.SetTimeout(2*time.Second).R().
		SetHeader(restful.HEADER_ContentType, restful.MIME_JSON).
		SetAuthToken(h.token).
		SetBody(register).Post(url)
	if err != nil {
		return err
	}

	if resp.StatusCode() != 200 {
		dump, e := httputil.DumpRequest(resp.Request.RawRequest, true)
		if e == nil {
			klog.Errorf("Failed to get response body=%s url=%s", string(dump), url)
		}

		return errors.New(string(resp.Body()))
	}

	return nil
}

func (h *HelmOps) Uninstall() error {
	return h.UninstallAll()
}
