package userspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// A retry can run after the namespace controller removed Helm history
// and namespaced RBAC. Only a live, matching tenant can still need Helm.
func (d *Deleter) DeleteUserResource(ctx context.Context) error {
	var user iamv1alpha2.User
	if err := d.Get(ctx, client.ObjectKey{Name: d.user}, &user); err != nil {
		return err
	}
	if user.UID == "" || user.DeletionTimestamp == nil || !slices.Contains(user.Finalizers, security.UserFinalizer) {
		return fmt.Errorf("user is not being deleted")
	}
	space, err := d.activeNamespace(ctx, utils.UserspaceName(d.user), user.UID)
	if err != nil {
		return err
	}
	system, err := d.activeNamespace(ctx, "user-system-"+d.user, user.UID)
	if err != nil {
		return err
	}
	if err := d.uninstallUserApps(ctx, user.UID); err != nil {
		return err
	}
	if space != nil {
		actionCfg, settings, err := helm.InitConfig(d.k8sConfig, space.Name)
		if err != nil {
			return err
		}
		d.helmCfg.ActionCfg = actionCfg
		d.helmCfg.Settings = settings
		if err := d.uninstallSysApps(ctx); err != nil {
			return err
		}
	}
	if err := d.clearAppManagers(ctx); err != nil {
		return err
	}
	if space != nil {
		if err := helm.UninstallCharts(d.helmCfg.ActionCfg, "launcher-"+d.user); err != nil {
			return err
		}
	}
	for _, ns := range []*corev1.Namespace{space, system} {
		if ns != nil {
			if err := d.Delete(ctx, ns, client.Preconditions{UID: &ns.UID}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	var binding iamv1alpha2.GlobalRoleBinding
	if err := d.Get(ctx, client.ObjectKey{Name: d.user}, &binding); err != nil {
		return client.IgnoreNotFound(err)
	}
	return client.IgnoreNotFound(d.Delete(ctx, &binding, client.Preconditions{UID: &binding.UID, ResourceVersion: &binding.ResourceVersion}))
}

func (d *Deleter) activeNamespace(ctx context.Context, name string, tenant types.UID) (*corev1.Namespace, error) {
	var ns corev1.Namespace
	if err := d.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	if ns.DeletionTimestamp != nil || ns.Status.Phase == corev1.NamespaceTerminating {
		return nil, nil
	}
	owner, pin := ns.Labels[security.NamespaceOwnerLabel], ns.Labels[security.TenantUID]
	if ns.UID == "" || ns.Status.Phase != corev1.NamespaceActive || (pin != "" && pin != string(tenant)) ||
		(owner != "" && owner != d.user) {
		return nil, fmt.Errorf("unverified namespace %s during user deletion", name)
	}
	return &ns, nil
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

func (d *Deleter) uninstallUserApps(ctx context.Context, tenant types.UID) error {
	var appList appv1alpha1.ApplicationList
	err := d.List(ctx, &appList)
	if err != nil {
		return err
	}

	for i := range appList.Items {
		a := &appList.Items[i]
		if a.Spec.Owner != d.user || d.isSysApps(a) {
			continue
		}
		ns, err := d.activeNamespace(ctx, a.Spec.Namespace, tenant)
		if err != nil {
			return err
		}
		if ns == nil {
			continue
		}
		if strings.HasPrefix(ns.Name, "os-") || apputils.IsProtectedNamespace(ns.Name) ||
			!apputils.MatchesAppNamespace(ns, a.Spec.Name, d.user, false) {
			return fmt.Errorf("unverified application namespace %s", ns.Name)
		}
		actionCfg, _, err := helm.InitConfig(d.k8sConfig, ns.Name)
		if err != nil {
			return err
		}
		if err := helm.UninstallCharts(actionCfg, a.Spec.Name); err != nil {
			return fmt.Errorf("uninstall %s in %s: %w", a.Spec.Name, ns.Name, err)
		}
		if err := d.Delete(ctx, ns, client.Preconditions{UID: &ns.UID}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}

	return nil
}

func (d *Deleter) uninstallSysApps(ctx context.Context) error {
	sysApps, err := userspace.GetAppsFromDirectory(constants.UserChartsPath + "/apps")
	if err != nil {
		return err
	}

	for _, appname := range sysApps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := helm.UninstallCharts(d.helmCfg.ActionCfg, helm.ReleaseName(appname, d.user)); err != nil {
			return fmt.Errorf("uninstall system chart %s: %w", appname, err)
		}
	}
	return nil
}

func (d *Deleter) clearAppManagers(ctx context.Context) error {
	var managers appv1alpha1.ApplicationManagerList
	if err := d.List(ctx, &managers); err != nil {
		return err
	}
	for i := range managers.Items {
		am := &managers.Items[i]
		if am.Spec.AppOwner == d.user && am.DeletionTimestamp == nil {
			if err := d.Delete(ctx, am, client.Preconditions{UID: &am.UID, ResourceVersion: &am.ResourceVersion}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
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
