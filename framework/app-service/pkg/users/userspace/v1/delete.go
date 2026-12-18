package userspace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace/templates"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"

	"helm.sh/helm/v3/pkg/storage/driver"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	checkLauncherRunning  = "Running"
	checkLauncherNoExists = "NotExists"
)

type Deleter struct {
	client.Client              // k8s session client
	k8sConfig     *rest.Config // k8s service account config
	user          string
	helmCfg       helm.Config
}

func NewDeleter(client client.Client, config *rest.Config, user string) *Deleter {
	return &Deleter{
		Client:    client,
		k8sConfig: config,
		user:      user,
	}
}

func (d *Deleter) DeleteUserResource(ctx context.Context, verify func(context.Context) error) error {
	if err := d.uninstallUserApps(ctx, verify); err != nil {
		return err
	}

	userspaceName := utils.UserspaceName(d.user)
	actionCfg, settings, err := helm.InitConfig(d.k8sConfig, userspaceName)
	if err != nil {
		return err
	}
	d.helmCfg.ActionCfg = actionCfg
	d.helmCfg.Settings = settings

	if err := d.uninstallSysApps(ctx, verify); err != nil {
		return err
	}
	if err := verify(ctx); err != nil {
		return err
	}
	if err := d.clearLauncher(fmt.Sprintf("launcher-%s", d.user)); err != nil {
		return err
	}
	if err := d.deleteNamespace(ctx, verify); err != nil {
		return err
	}
	return d.findAndDeleteResource(ctx, verify, d.user, &iamv1alpha2.GlobalRoleBinding{})
}

func (d *Deleter) deleteNamespace(ctx context.Context, verify func(context.Context) error) error {
	userSystem := templates.NewUserSystem(d.user)
	for _, name := range []string{utils.UserspaceName(d.user), userSystem.Name} {
		if err := d.findAndDeleteResource(ctx, verify, name, &corev1.Namespace{}); err != nil {
			return fmt.Errorf("delete user namespace %s: %w", name, err)
		}
	}
	return nil
}

func (d *Deleter) findAndDeleteResource(ctx context.Context, verify func(context.Context) error, name string, obj client.Object) error {
	if err := d.Get(ctx, types.NamespacedName{Name: name}, obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	return d.deleteResource(ctx, verify, obj)
}

func (d *Deleter) deleteResource(ctx context.Context, verify func(context.Context) error, obj client.Object) error {
	if err := verify(ctx); err != nil {
		return err
	}
	uid := obj.GetUID()
	return client.IgnoreNotFound(d.Delete(ctx, obj, client.Preconditions{UID: &uid}))
}

func (d *Deleter) clearLauncher(launchername string) error {

	err := helm.UninstallCharts(d.helmCfg.ActionCfg, launchername)
	if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
		klog.Errorf("failed to uninstall %s", launchername)
		return err
	}

	return nil
}

func (d *Deleter) findPVC(ctx context.Context, userspace string) (
	res *struct{ userspacePvc, userspacePv, appCachePvc, appCacheHostPath, dbdataPvc, dbdataHostPath string },
	err error) {
	var sts appsv1.StatefulSet
	err = d.Get(ctx, types.NamespacedName{Name: "bfl", Namespace: userspace}, &sts)
	if err != nil {
		klog.Errorf("Failed to get sts bfl userspace=%s err=%v", userspace, err)
		return nil, err
	}

	var ok bool
	res = &struct{ userspacePvc, userspacePv, appCachePvc, appCacheHostPath, dbdataPvc, dbdataHostPath string }{}
	res.userspacePvc, ok = sts.Annotations["userspace_pvc"]
	if !ok {
		return nil, errors.New("userspace PVC not found")
	}

	res.userspacePv, ok = sts.Annotations["userspace_pv"]
	if !ok {
		return nil, errors.New("userspace PV not found")
	}

	res.appCachePvc, ok = sts.Annotations["appcache_pvc"]
	if !ok {
		return nil, errors.New("appcache PVC not found")
	}

	res.appCacheHostPath, ok = sts.Annotations["appcache_hostpath"]
	if !ok {
		return nil, errors.New("appcache PVC not found")
	}

	res.dbdataPvc, ok = sts.Annotations["dbdata_pvc"]
	if !ok {
		return nil, errors.New("dbdata PVC not found")
	}

	res.dbdataHostPath, ok = sts.Annotations["dbdata_hostpath"]
	if !ok {
		return nil, errors.New("dbdata PVC not found")
	}

	return res, nil
}

func (d *Deleter) uninstallUserApps(ctx context.Context, verify func(context.Context) error) error {
	var apps appv1alpha1.ApplicationList
	if err := d.List(ctx, &apps); err != nil {
		return err
	}
	for _, app := range apps.Items {
		if app.Spec.Owner != d.user || d.isSysApps(&app) {
			continue
		}
		actionCfg, _, err := helm.InitConfig(d.k8sConfig, app.Spec.Namespace)
		if err != nil {
			return fmt.Errorf("initialize Helm to uninstall %s: %w", app.Spec.Name, err)
		}
		if err := verify(ctx); err != nil {
			return err
		}
		if err := helm.UninstallCharts(actionCfg, app.Spec.Name); err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
			return fmt.Errorf("uninstall application %s: %w", app.Spec.Name, err)
		}
		name := fmt.Sprintf("%s-%s-%s", app.Spec.Name, app.Spec.Owner, app.Spec.Name)
		if err := d.findAndDeleteResource(ctx, verify, name, &appv1alpha1.ApplicationManager{}); err != nil {
			return fmt.Errorf("delete application manager %s: %w", name, err)
		}
		if err := d.findAndDeleteResource(ctx, verify, app.Spec.Namespace, &corev1.Namespace{}); err != nil {
			return fmt.Errorf("delete application namespace %s: %w", app.Spec.Namespace, err)
		}
	}
	return nil
}

func (d *Deleter) uninstallSysApps(ctx context.Context, verify func(context.Context) error) error {
	sysApps, err := userspace.GetAppsFromDirectory(constants.UserChartsPath + "/apps")
	if err != nil {
		return err
	}
	for _, appName := range sysApps {
		if err := verify(ctx); err != nil {
			return err
		}
		release := helm.ReleaseName(appName, d.user)
		if err := helm.UninstallCharts(d.helmCfg.ActionCfg, release); err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
			return fmt.Errorf("uninstall system application %s: %w", appName, err)
		}
	}
	var appManagers appv1alpha1.ApplicationManagerList
	if err := d.List(ctx, &appManagers); err != nil {
		return err
	}
	for _, manager := range appManagers.Items {
		if manager.Spec.AppOwner != d.user {
			continue
		}
		if err := d.deleteResource(ctx, verify, &manager); err != nil {
			return fmt.Errorf("delete application manager %s: %w", manager.Name, err)
		}
	}
	return nil
}

func (d *Deleter) checkLauncher(ctx context.Context, userspace string, runningOrExists string) (*corev1.Pod, error) {
	var (
		bfl          *corev1.Pod
		observations int
	)

	err := wait.PollImmediate(time.Second, 5*time.Minute, func() (bool, error) {
		var pods corev1.PodList
		selector, _ := labels.Parse("tier=bfl")

		err := d.List(ctx, &pods, &client.ListOptions{LabelSelector: selector, Namespace: userspace})
		if err != nil {
			return true, err
		}

		// check not exists
		if len(pods.Items) == 0 && runningOrExists == checkLauncherNoExists {
			return true, nil
		}

		if err == nil && len(pods.Items) > 0 {
			observations++
		}

		if observations >= 2 {
			if len(pods.Items) > 0 {
				pod := pods.Items[0]
				// check bfl is running, and return the bfl
				if pod.Status.Phase == corev1.PodRunning && runningOrExists == checkLauncherRunning {
					bfl = &pod
					return true, nil
				}
			}
		}
		return false, nil
	})

	return bfl, err
}

func (d *Deleter) isSysApps(app *appv1alpha1.Application) bool {
	userspace := utils.UserspaceName(d.user)
	return app.Spec.Namespace == userspace
}
