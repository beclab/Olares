package appinstaller

import (
	"errors"
	"fmt"
	iam "github.com/beclab/api/iam/v1alpha2"
	"k8s.io/client-go/dynamic"
	"os"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appdatacleanup"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/tapr"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/storage/driver"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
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
		klog.Errorf("Failed to clear app cache: %v", err)
	}
	if deleteData {
		// Non-fatal: the release is already gone, so a failed data wipe must
		// not block namespace teardown.
		if err := h.ClearData(client, appDataDirs); err != nil {
			klog.Errorf("Failed to clear app data: %v", err)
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
	// A previous rollback can have completed Helm and namespace deletion
	// before a later cleanup step failed. Its local Secret grant is gone.
	ns, lookupErr := client.CoreV1().Namespaces().Get(h.ctx, namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(lookupErr) {
		return nil
	}
	if lookupErr != nil {
		return lookupErr
	}
	if os.Getenv("TRAFFIC_INSTALLATION_UID") != "" && namespace == h.app.Namespace {
		if err := h.clearProviderAccess(); err != nil {
			return err
		}
	}
	if !apputils.IsProtectedNamespace(namespace) {
		if err := h.checkRemoval(ns); err != nil {
			return err
		}
		if ns.DeletionTimestamp != nil {
			h.ReleaseOlaresCLICredential()
			return nil
		}
		pvcs, err := client.CoreV1().PersistentVolumeClaims(namespace).List(h.ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, pvc := range pvcs.Items {
			err = client.CoreV1().PersistentVolumeClaims(pvc.Namespace).Delete(h.ctx, pvc.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &pvc.UID}})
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

	// Receiver and caller UIDs are rechecked by the mesh controller.
	// Removing the workload withdraws its grant without a tenant proxy.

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
	if err := h.validateCleanup(appCacheDirs); err != nil {
		return err
	}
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

func (h *HelmOps) ClearData(client kubernetes.Interface, dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	if err := h.validateCleanup(dirs); err != nil {
		return err
	}
	rec, err := h.cleanupRecord(client)
	if err != nil {
		return err
	}
	if err := appdatacleanup.Save(h.ctx, client, rec); err != nil {
		return err
	}
	return appdatacleanup.Finish(h.ctx, client, rec)
}

func (h *HelmOps) cleanupRecord(client kubernetes.Interface) (appdatacleanup.Record, error) {
	var zero appdatacleanup.Record
	name := fmt.Sprintf("%s-%s", h.app.Namespace, h.app.AppName)
	am, err := h.client.AppClient.AppV1alpha1().ApplicationManagers().Get(h.ctx, name, metav1.GetOptions{})
	if err != nil {
		return zero, err
	}
	if am.UID == "" || am.Spec.AppName != h.app.AppName || am.Spec.AppNamespace != h.app.Namespace || am.Spec.AppOwner != h.app.OwnerName || am.Annotations["bytetrade.io/delete-data"] != "true" {
		return zero, errors.New("missing data removal intent")
	}
	dc, err := dynamic.NewForConfig(h.kubeConfig)
	if err != nil {
		return zero, err
	}
	user, err := dc.Resource(iam.SchemeGroupVersion.WithResource("users")).Get(h.ctx, h.app.OwnerName, metav1.GetOptions{})
	if err != nil {
		return zero, err
	}
	created := user.GetCreationTimestamp()
	if user.GetUID() == "" || user.GetDeletionTimestamp() != nil || created.IsZero() || !created.Before(&am.CreationTimestamp) {
		return zero, errors.New("cannot establish original owner")
	}
	uid := string(user.GetUID())
	sts, err := client.AppsV1().StatefulSets("user-space-"+h.app.OwnerName).Get(h.ctx, "bfl", metav1.GetOptions{})
	if err != nil {
		klog.Errorf("app data cleanup directory lookup failed owner=%s: %v", h.app.OwnerName, err)
		return zero, err
	}
	userspace, cache := sts.Annotations["userspace_pvc"], sts.Annotations["appcache_pvc"]
	if userspace == "" {
		return zero, errors.New("directory name is not recorded")
	}
	return appdatacleanup.Record{Owner: h.app.OwnerName, App: h.app.AppName, UID: uid, Userspace: userspace, Appcache: cache}, nil
}

func (h *HelmOps) validateCleanup(dirs []string) error {
	if len(dirs) == 0 || len(validation.IsDNS1123Label(h.app.OwnerName)) != 0 || len(validation.IsDNS1123Label(h.app.AppName)) != 0 {
		return errors.New("invalid Files cleanup identity")
	}
	// A chart can mount arbitrary directories. Only its own release directory
	// is eligible for cleanup, even when several workloads mounted it.
	for _, dir := range dirs {
		if dir != h.app.AppName {
			return errors.New("unsafe Files cleanup directory")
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
		ns, err := client.CoreV1().Namespaces().Get(h.ctx, namespace, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := h.checkRemoval(ns); err != nil {
			return err
		}
		err = client.CoreV1().Namespaces().Delete(h.ctx, namespace, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &ns.UID, ResourceVersion: &ns.ResourceVersion}})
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
