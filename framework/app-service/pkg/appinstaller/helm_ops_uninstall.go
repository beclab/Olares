package appinstaller

import (
	"errors"
	"fmt"
	"k8s.io/apimachinery/pkg/util/validation"
	"net/http"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/tapr"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"

	"github.com/go-resty/resty/v2"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/storage/driver"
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
	if err := h.RevokeProviderAccess(namespace, releaseName); err != nil {
		return err
	}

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

	// Also covers the install-failure path, which tears down through the same
	// call, so a grant minted for an install that never finished is revoked
	// instead of outliving it.
	h.ReleaseOlaresCLICredential()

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

func (h *HelmOps) ClearCache(client kubernetes.Interface, dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	nodes, err := client.CoreV1().Nodes().List(h.ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	var failures []error
	for _, n := range nodes.Items {
		if err := h.clearDirectory(dirs, n.Name, true); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (h *HelmOps) ClearData(_ kubernetes.Interface, dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	return h.clearDirectory(dirs, "", false)
}

func (h *HelmOps) clearDirectory(dirs []string, node string, cache bool) error {
	// Mount paths are untrusted. Never delegate arbitrary host paths to Files.
	if len(validation.IsDNS1123Label(h.app.OwnerName)) != 0 || len(validation.IsDNS1123Label(h.app.AppName)) != 0 {
		return errors.New("invalid cleanup owner or release")
	}
	for _, dir := range dirs {
		if dir != h.app.AppName {
			return errors.New("refusing cleanup outside the release directory")
		}
	}
	url := constants.AppDataDirURL
	r := resty.New().SetTimeout(5*time.Second).SetRedirectPolicy(resty.NoRedirectPolicy()).R().SetContext(h.ctx).
		SetHeader("l5d-require-id", "files-server.os-framework.serviceaccount.identity.os-mesh.cluster.local").
		SetHeader("X-Bfl-User", h.app.OwnerName)
	if cache {
		if len(validation.IsDNS1123Subdomain(node)) != 0 {
			return errors.New("invalid cleanup node")
		}
		url = constants.AppCacheDirURL
		r.SetHeader("X-Terminus-Node", node)
	}
	res, err := r.SetBody(map[string][]string{"dirents": apputils.FormatCacheDirs([]string{h.app.AppName})}).Delete(url)
	if err != nil {
		return err
	}
	if res.StatusCode() != http.StatusOK {
		return fmt.Errorf("Files cleanup failed: HTTP %d", res.StatusCode())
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

func (h *HelmOps) Uninstall() error {
	return h.UninstallAll()
}
