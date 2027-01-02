package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/cache"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/pkg/generated/clientset/versioned"

	"github.com/thoas/go-funk"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/storage/driver"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

const (
	applicationFinalizer = "finalizers.bytetrade.io/application"
)

var protectedRelease = []string{"headscale"}

// ApplicationReconciler reconciles a Application object
type ApplicationReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	AppClientset versioned.Interface
	Kubeconfig   *rest.Config
}

//+kubebuilder:rbac:groups=app.bytetrade.io,resources=applications,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=applications/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=applications/finalizers,verbs=update

func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctrl.Log.Info("reconcile request", "name", req.Name, "namespace", req.Namespace)

	if req.Namespace == "" {
		// ignore for-input object watch
		return ctrl.Result{}, nil
	}

	validAppObjects := make(map[string]client.Object)
	deletingObjects := make(map[string]client.Object)

	reqAppNames := strings.Split(req.Name, ",")
	for _, name := range reqAppNames {
		// init requested app object
		validAppObjects[name] = nil
	}

	// get deployments installed by app installer
	findAppObject := func(list client.ObjectList) error {
		if err := r.List(ctx, list, client.InNamespace(req.Namespace)); err == nil {
			listObjects, err := apimeta.ExtractList(list)
			if err != nil {
				ctrl.Log.Error(err, "extract list error", "name label", req.Name, "namespace", req.Namespace)
				return err
			}

			for _, o := range listObjects {
				d := o.(client.Object)
				if owner, ok := d.GetLabels()[constants.ApplicationOwnerLabel]; !ok || owner == "" {
					// ignore ownerless deployments
					continue
				}
				if middleware, ok := d.GetLabels()[constants.ApplicationMiddlewareLabel]; ok && middleware == "true" {
					continue
				}
				// for multi-app in one deployment/statefulset, we can not find only one object via
				// namespace and label filter, so have to filter in object list
				apps := getAppName(d)
				if len(apps) == 0 {
					continue
				}
				klog.Infof("apps: %v", apps)
				for _, name := range apps {
					// found a valid app object
					if d.GetDeletionTimestamp() == nil {
						validAppObjects[name] = d
						klog.Infof("valid app name: %s", name)
					} else {
						deletingObjects[name] = d
						klog.Infof("deleting app name: %s", name)
					} // end if deployment is deleted
				}

			} // end loop deployment.Items
		} else {
			ctrl.Log.Error(err, "list deployments or statefulset error", "name label", req.Name, "namespace", req.Namespace)
			return err
		} // end if get deployments list

		return nil
	}

	var deployemnts appsv1.DeploymentList
	err := findAppObject(&deployemnts)
	if err != nil {
		return ctrl.Result{}, err
	}

	// try to get statefulset
	var statefulsets appsv1.StatefulSetList
	err = findAppObject(&statefulsets)
	if err != nil {
		return ctrl.Result{}, err
	}

	for name := range deletingObjects {
		if _, ok := validAppObjects[name]; !ok {
			validAppObjects[name] = nil
		}
	}

	var result ctrl.Result
	for name, validAppObject := range validAppObjects {
		app, err := r.AppClientset.AppV1alpha1().Applications().Get(ctx, fmtAppName(name, req.Namespace), metav1.GetOptions{})
		klog.Infof("get app err=%v, validateAPpis nil %v,app=%v", err, validAppObject == nil, fmtAppName(name, req.Namespace))
		if validAppObject != nil {
			// create or update application
			if err != nil {
				if apierrors.IsNotFound(err) {
					// check if a new deployment created or not
					ctrl.Log.Info("create app from deployment watching", "name", validAppObject.GetName(), "namespace", validAppObject.GetNamespace(), "appname", name)
					err = r.createApplication(ctx, req, validAppObject, name)
					if err != nil {
						ctrl.Log.Info("create app failed", "app", name, "err", err)
						return ctrl.Result{}, err
					}
					continue
				}
				return ctrl.Result{}, err
			} // end if error

			ctrl.Log.Info("Application update", "name", app.Name, "spec.name", app.Spec.Name, "spec.owner", app.Spec.Owner)
			pending, err := r.syncCredentials(ctx, app)
			if err != nil {
				return ctrl.Result{}, err
			}
			if pending {
				result.RequeueAfter = 10 * time.Second
			}
			err = r.updateApplication(ctx, req, validAppObject, app, name)
			if err != nil {
				return ctrl.Result{Requeue: true}, err
			}
			//}
		} else {
			// deployment or statefulset is nil, delete application
			if err == nil && app != nil {
				ctrl.Log.Info("Application delete", "name", app.Name, "spec.name", app.Spec.Name, "spec.owner", app.Spec.Owner)
				err = r.Delete(ctx, app.DeepCopy())
				if err != nil && !apierrors.IsNotFound(err) {
					return ctrl.Result{}, err
				}
				if funk.Contains(protectedRelease, app.Spec.Name) {
					return ctrl.Result{}, nil
				}
				err = r.clearHelmHistory(app.Spec.Name, app.Spec.Namespace)
				if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
					return ctrl.Result{RequeueAfter: 2 * time.Second}, err
				}

			} else if apierrors.IsNotFound(err) {
				// app not found, just return
				return ctrl.Result{}, nil
			}
		}
	}
	return result, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *ApplicationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	c, err := ctrl.NewControllerManagedBy(mgr).
		For(&appv1alpha1.Application{}).
		Build(r)

	if err != nil {
		return err
	}

	// watch the application enqueue formarted request
	err = c.Watch(source.Kind(
		mgr.GetCache(),
		&appv1alpha1.Application{},
		handler.TypedEnqueueRequestsFromMapFunc(
			func(ctx context.Context, app *appv1alpha1.Application) []reconcile.Request {
				return []reconcile.Request{{NamespacedName: types.NamespacedName{
					Name:      app.Spec.Name,
					Namespace: app.Spec.Namespace}},
				}
			}),
	))

	if err != nil {
		return err
	}

	// An upgrade can change the declared credentials without touching the workload.
	err = c.Watch(source.Kind(
		mgr.GetCache(),
		&appv1alpha1.ApplicationManager{},
		handler.TypedEnqueueRequestsFromMapFunc(
			func(ctx context.Context, am *appv1alpha1.ApplicationManager) []reconcile.Request {
				return []reconcile.Request{{NamespacedName: types.NamespacedName{
					Name:      am.Spec.AppName,
					Namespace: am.Spec.AppNamespace}},
				}
			}),
		predicate.TypedFuncs[*appv1alpha1.ApplicationManager]{
			CreateFunc: func(event.TypedCreateEvent[*appv1alpha1.ApplicationManager]) bool { return false },
			DeleteFunc: func(event.TypedDeleteEvent[*appv1alpha1.ApplicationManager]) bool { return false },
			UpdateFunc: func(e event.TypedUpdateEvent[*appv1alpha1.ApplicationManager]) bool {
				return e.ObjectOld.Spec.Config != e.ObjectNew.Spec.Config
			},
		},
	))
	if err != nil {
		return err
	}

	watches := []client.Object{
		&appsv1.Deployment{},
		&appsv1.StatefulSet{},
	}

	// watch the object installed by app-installer
	for _, w := range watches {
		if err = r.addWatch(c, mgr.GetCache(), w); err != nil {
			return err
		}
	}
	return nil
}

func (r *ApplicationReconciler) addWatch(c controller.Controller, cache cache.Cache, watchedObject client.Object) error {
	return c.Watch(source.Kind(
		cache,
		watchedObject,
		handler.EnqueueRequestsFromMapFunc(
			func(ctx context.Context, h client.Object) []reconcile.Request {
				appNames := getAppName(h)
				return []reconcile.Request{{NamespacedName: types.NamespacedName{
					Name:      strings.Join(appNames, ","),
					Namespace: h.GetNamespace()}}}
			}),
		predicate.Funcs{
			UpdateFunc: func(e event.UpdateEvent) bool {
				return isApp(e.ObjectNew, e.ObjectOld)
			},
			CreateFunc: func(e event.CreateEvent) bool {
				return isApp(e.Object)
			},
			DeleteFunc: func(e event.DeleteEvent) bool {
				return isApp(e.Object)
			},
		},
	))
}

// TODO: get application other spec info
// TODO: make sure entrance service is applied
func (r *ApplicationReconciler) createApplication(ctx context.Context, req ctrl.Request,
	deployment client.Object, name string) error {
	owner := deployment.GetLabels()[constants.ApplicationOwnerLabel]
	appNames := getAppName(deployment)
	isMultiApp := len(appNames) > 1
	icon := getAppIcon(deployment)
	entrancesMap, err := r.getEntranceServiceAddress(ctx, deployment, isMultiApp)
	if err != nil {
		ctrl.Log.Error(err, "get entrance error")
	}
	servicePortsMap, err := r.getAppPorts(ctx, deployment, isMultiApp)
	if err != nil {
		klog.Warningf("get app ports err=%v", err)
	}
	tailScale, err := r.getAppTailScale(deployment)
	if err != nil {
		klog.Warningf("get app tailscale acls err=%v", err)
	}

	var appid string
	var isSysApp bool
	if userspace.IsSysApp(name) {
		appid = name
		isSysApp = true
	} else {
		appid = appcfg.AppName(name).GetAppID()
	}
	settings, sharedEntrances := r.getAppSettings(ctx, name, appid, owner, deployment, isMultiApp, entrancesMap[name])
	meshinagent.ApplyDecide(name, settings, meshinagent.DefaultRules(), appcfg.IsShared(deployment))

	rawAppName := name
	if deployment.GetLabels()[constants.ApplicationRawAppNameLabel] != "" {
		rawAppName = deployment.GetLabels()[constants.ApplicationRawAppNameLabel]
	}
	appLabels := map[string]string{}
	if v, ok := deployment.GetLabels()[constants.AppApiVersionLabel]; ok && v != "" {
		appLabels[constants.AppApiVersionLabel] = v
	}
	if v, ok := deployment.GetLabels()[constants.AppSharedLabel]; ok && v != "" {
		appLabels[constants.AppSharedLabel] = v
	}
	if v, ok := deployment.GetLabels()[constants.AppClonedFromKey]; ok && v != "" {
		appLabels[constants.AppClonedFromKey] = v
	}
	if v, ok := deployment.GetLabels()[constants.AppChartOwnerKey]; ok && v != "" {
		appLabels[constants.AppChartOwnerKey] = v
	}
	// create the application cr
	newapp := &appv1alpha1.Application{
		TypeMeta: metav1.TypeMeta{},
		ObjectMeta: metav1.ObjectMeta{
			Name:   fmtAppName(name, req.Namespace),
			Labels: appLabels,
		},
		Spec: appv1alpha1.ApplicationSpec{
			Name:            name,
			RawAppName:      rawAppName,
			Appid:           appid,
			IsSysApp:        isSysApp,
			Namespace:       req.Namespace,
			Owner:           owner, // get from deployment
			DeploymentName:  deployment.GetName(),
			Entrances:       entrancesMap[name],
			SharedEntrances: sharedEntrances,
			Ports:           servicePortsMap[name],
			Icon:            icon[name],
			Settings:        settings,
		},
	}
	if tailScale != nil {
		newapp.Spec.TailScale = *tailScale
	}
	if newapp.Annotations == nil {
		newapp.Annotations = map[string]string{}
	}
	newapp.Annotations = meshinagent.WriteDecideAnnotations(newapp.Annotations, settings)
	if err := gateway.ApplyRouteModeAnnotation(ctx, r.Client, newapp); err != nil {
		klog.Warningf("apply gateway route-mode for new app %s err=%v", name, err)
	}
	if err := r.bindAccessAccount(ctx, deployment, newapp.Annotations); err != nil {
		return err
	}
	// A CR without a declaration means the app no longer asks, which takes back
	// what the user granted. A rebuilt CR must therefore carry it from the start.
	if newapp.Spec.Credentials, _, err = r.declaredCredentials(ctx, newapp); err != nil {
		return err
	}
	app, err := r.AppClientset.AppV1alpha1().Applications().Create(ctx, newapp, metav1.CreateOptions{})
	if err != nil {
		ctrl.Log.Error(err, "create application error")
	} else {
		inject := strings.EqualFold(strings.TrimSpace(settings[meshinagent.AnnotDecide]), "true")
		if merr := r.syncCallerMeshAccess(ctx, req.Namespace, name, inject); merr != nil {
			klog.Errorf("mesh-xport: caller ns mesh access after create %s: %v", req.Namespace, merr)
		}
		meshinagent.EnqueueCreateIfInject(ctx, app)
	}
	now := metav1.Now()
	appCopy := app.DeepCopy()
	if userspace.IsSysApp(app.Spec.Name) {
		err = apputils.CreateSysAppMgr(app.Spec.Name, app.Spec.Owner)
		if err != nil {
			klog.Errorf("Failed to create applicationmanagers for system app=%s err=%v", app.Spec.Name, err)
		}
	}

	app.Status.StatusTime = &now
	app.Status.UpdateTime = &now
	app.Status.State = appv1alpha1.AppNotReady.String()

	entranceStatues := make([]appv1alpha1.EntranceStatus, 0, len(app.Spec.Entrances))

	for _, e := range app.Spec.Entrances {
		if e.Skip {
			continue
		}
		state := appv1alpha1.EntranceNotReady
		if userspace.IsSysApp(app.Spec.Name) {
			state = appv1alpha1.EntranceRunning
		}
		entranceStatues = append(entranceStatues, appv1alpha1.EntranceStatus{
			Name:       e.Name,
			State:      state,
			StatusTime: &now,
			Reason:     state.String(),
		})
	}
	app.Status.EntranceStatuses = entranceStatues

	err = r.Status().Patch(ctx, app, client.MergeFrom(appCopy))
	if err != nil {
		klog.Infof("Failed to patch err=%v", err)
	}

	return err
}

// Bind only once per controller UID. A ServiceAccount recreated under
// the same name must not inherit the previous workload's authorization.
func (r *ApplicationReconciler) bindAccessAccount(ctx context.Context, work client.Object, annotations map[string]string) error {
	if os.Getenv("TRAFFIC_INSTALLATION_UID") == "" || work.GetUID() == "" {
		return nil
	}
	var template *corev1.PodTemplateSpec
	switch o := work.(type) {
	case *appsv1.Deployment:
		template = &o.Spec.Template
	case *appsv1.StatefulSet:
		template = &o.Spec.Template
	default:
		return fmt.Errorf("unsupported application controller")
	}
	access.RecordDirectPorts(annotations, template)
	if annotations[access.WorkloadKey] == string(work.GetUID()) {
		return nil
	}
	name := template.Spec.ServiceAccountName
	delete(annotations, access.AccountKey)
	delete(annotations, access.AccountNameKey)
	delete(annotations, access.RequestDigestKey)
	delete(annotations, access.RequestRevisionKey)
	if name != "" && name != "default" {
		var account corev1.ServiceAccount
		if err := r.Get(ctx, client.ObjectKey{Namespace: work.GetNamespace(), Name: name}, &account); err != nil {
			return err
		}
		if account.UID == "" || account.DeletionTimestamp != nil {
			return fmt.Errorf("application account unavailable")
		}
		annotations[access.AccountKey] = string(account.UID)
		annotations[access.AccountNameKey] = name
	}
	annotations[access.WorkloadKey] = string(work.GetUID())
	return nil
}

func (r *ApplicationReconciler) updateApplication(ctx context.Context, req ctrl.Request,
	deployment client.Object, app *appv1alpha1.Application, name string) error {
	// Skip full update if triggered by app modification (not deployment change),
	// but still refresh SharedCallerDecide so settings-only patches (clear deps,
	// Market toggle) update annotations without waiting for a workload bump.
	if app.Annotations != nil {
		if lastVersion := app.Annotations[deploymentResourceVersionAnnotation]; lastVersion == deployment.GetResourceVersion() && (os.Getenv("TRAFFIC_INSTALLATION_UID") == "" || app.Annotations[access.WorkloadKey] == string(deployment.GetUID())) {
			klog.Infof("skip full updateApplication: deployment %s unchanged; sync SharedCallerDecide only", deployment.GetName())
			return r.syncSharedCallerDecide(ctx, app)
		}
	}

	appCopy := app.DeepCopy()
	appNames := getAppName(deployment)
	isMultiApp := len(appNames) > 1

	tailScale, err := r.getAppTailScale(deployment)
	if err != nil {
		klog.Errorf("failed to get tailscale err=%v", err)
	}

	owner := deployment.GetLabels()[constants.ApplicationOwnerLabel]
	klog.Infof("in updateApplication ....appname: %v", app.Spec.Name)
	icons := getAppIcon(deployment)
	var icon string

	icon = icons[name]

	entrancesMap, err := r.getEntranceServiceAddress(ctx, deployment, isMultiApp)
	if err != nil {
		ctrl.Log.Error(err, "get entrance error")
	}
	servicePortsMap, err := r.getAppPorts(ctx, deployment, isMultiApp)
	if err != nil {
		klog.Warningf("get app ports err=%v", err)
	}
	var appid string
	if userspace.IsSysApp(name) {
		appid = name
	} else {
		appid = appcfg.AppName(name).GetAppID()
	}
	settings, sharedEntrances := r.getAppSettings(ctx, name, appid, owner, deployment, isMultiApp, entrancesMap[name])
	// Preserve callee / intent / explicit decide already stored on the Application CR.
	if app.Spec.Settings != nil {
		for _, k := range []string{
			meshinagent.SettingOptOutMesh,
			meshinagent.SettingSharedAppDeps,
			meshinagent.SettingClusterAppRef,
			meshinagent.SettingAppRef,
			meshinagent.SettingNeedsSharedAccess,
			meshinagent.AnnotDecide,
			meshinagent.AnnotDecideSource,
			meshinagent.AnnotDecideEdges,
			meshinagent.AnnotDecideRuleID,
		} {
			if strings.TrimSpace(settings[k]) == "" {
				if v := strings.TrimSpace(app.Spec.Settings[k]); v != "" {
					settings[k] = v
				}
			}
		}
	}
	prevInject := meshinagent.DeclaresSharedCaller(app.Spec.Settings)
	if !prevInject && app.Annotations != nil {
		prevInject = strings.EqualFold(strings.TrimSpace(app.Annotations[meshinagent.AnnotDecide]), "true")
	}
	prevEdges := ""
	if app.Spec.Settings != nil {
		prevEdges = strings.TrimSpace(app.Spec.Settings[meshinagent.AnnotDecideEdges])
	}
	if prevEdges == "" && app.Annotations != nil {
		prevEdges = strings.TrimSpace(app.Annotations[meshinagent.AnnotDecideEdges])
	}
	meshinagent.ApplyDecide(name, settings, meshinagent.DefaultRules(), appcfg.IsShared(app))

	appCopy.Spec.Name = name
	appCopy.Spec.Namespace = deployment.GetNamespace()
	appCopy.Spec.Owner = owner
	appCopy.Spec.DeploymentName = deployment.GetName()
	appCopy.Spec.Icon = icon
	appCopy.Spec.SharedEntrances = sharedEntrances
	appCopy.Spec.Ports = servicePortsMap[name]

	// Base entrances follow chart truth from the deployment annotation. User
	// edits live in Spec.Settings (non-shared) or Spec.UserSettings (shared)
	// and are layered at read-time via EffectiveEntrances, so they survive this
	// overwrite.
	appCopy.Spec.Entrances = entrancesMap[name]

	if appCopy.Spec.Settings == nil {
		appCopy.Spec.Settings = make(map[string]string)
	}
	if settings["defaultThirdLevelDomainConfig"] != "" {
		appCopy.Spec.Settings["defaultThirdLevelDomainConfig"] = settings["defaultThirdLevelDomainConfig"]
	}

	if tailScale != nil {
		appCopy.Spec.TailScale = *tailScale
	}

	// Source the app version from the deployment annotation
	// (applications.app.bytetrade.io/version) populated in settings by
	// getAppSettings, so Spec.Settings["version"] stays consistent with the
	// manifest version stamped on the workload. Skip the assignment when the
	// annotation is missing/empty so we don't wipe a previously recorded
	// version.
	if v := settings["version"]; v != "" {
		appCopy.Spec.Settings["version"] = v
	}

	if v, ok := settings["mobileSupported"]; ok {
		appCopy.Spec.Settings["mobileSupported"] = v
	}
	for _, k := range meshinagent.DecideSettingKeys() {
		if v, ok := settings[k]; ok {
			appCopy.Spec.Settings[k] = v
		}
	}
	appCopy.Annotations = meshinagent.WriteDecideAnnotations(appCopy.Annotations, settings)

	// Record deployment resourceVersion to detect app-only modifications
	if appCopy.Annotations == nil {
		appCopy.Annotations = make(map[string]string)
	}
	klog.Infof("deploymentname: %s, version: %v", deployment.GetName(), deployment.GetResourceVersion())
	appCopy.Annotations[deploymentResourceVersionAnnotation] = deployment.GetResourceVersion()
	if err := r.bindAccessAccount(ctx, deployment, appCopy.Annotations); err != nil {
		return err
	}

	// Propagate the v3 schema marker and the shared marker from the
	// deployment so the Application CR carries them for downstream
	// visibility / proxy fan-out / NetworkPolicy decisions.
	if v, ok := deployment.GetLabels()[constants.AppApiVersionLabel]; ok && v != "" {
		if appCopy.Labels == nil {
			appCopy.Labels = make(map[string]string)
		}
		appCopy.Labels[constants.AppApiVersionLabel] = v
	}
	if v, ok := deployment.GetLabels()[constants.AppSharedLabel]; ok && v != "" {
		if appCopy.Labels == nil {
			appCopy.Labels = make(map[string]string)
		}
		appCopy.Labels[constants.AppSharedLabel] = v
	}
	if v, ok := deployment.GetLabels()[constants.AppClonedFromKey]; ok && v != "" {
		if appCopy.Labels == nil {
			appCopy.Labels = make(map[string]string)
		}
		appCopy.Labels[constants.AppClonedFromKey] = v
	}
	if v, ok := deployment.GetLabels()[constants.AppChartOwnerKey]; ok && v != "" {
		if appCopy.Labels == nil {
			appCopy.Labels = make(map[string]string)
		}
		appCopy.Labels[constants.AppChartOwnerKey] = v
	}

	// Run after the shared/api-version labels are propagated above so the
	// shared-app check sees the labels this Patch is about to persist.
	if err := gateway.ApplyRouteModeAnnotation(ctx, r.Client, appCopy); err != nil {
		klog.Warningf("apply gateway route-mode for app %s err=%v", appCopy.Spec.Name, err)
	}

	err = r.Patch(ctx, appCopy, client.MergeFrom(app))
	if err != nil {
		klog.Infof("update spec failed %v", err)
		return err
	}
	inject := strings.EqualFold(strings.TrimSpace(settings[meshinagent.AnnotDecide]), "true")
	if merr := r.syncCallerMeshAccess(ctx, appCopy.Spec.Namespace, appCopy.Spec.Name, inject); merr != nil {
		klog.Errorf("mesh-xport: caller ns mesh access after update %s: %v", appCopy.Spec.Namespace, merr)
		return merr
	}
	meshinagent.MaybeEnqueueAfterDecide(ctx, appCopy, prevInject, inject, prevEdges,
		strings.TrimSpace(settings[meshinagent.AnnotDecideEdges]), "")

	// NOTE: the aggregate Status.State is intentionally NOT recomputed here.
	// It is derived from the entrance statuses and converged by the
	// EntranceStatusManagerController whenever it updates EntranceStatuses
	// (see calAppState usage there). Recomputing it on Deployment changes was
	// both redundant and buggy: this path is short-circuited when the
	// deployment is unchanged, so the last entrance-ready transition after a
	// rollout could leave State stuck (entrances running but State=notReady).
	return err
}

// syncSharedCallerDecide re-runs Decide from Application.Spec.Settings and
// patches decide annotations/settings when facts drift (app-only reconcile).
// On Decide false→true (and related inject intent changes) it enqueues a
// rate-limited workload rollout — never on the user request path.
func (r *ApplicationReconciler) syncSharedCallerDecide(ctx context.Context, app *appv1alpha1.Application) error {
	settings := map[string]string{}
	if app.Spec.Settings != nil {
		for k, v := range app.Spec.Settings {
			settings[k] = v
		}
	}
	prevInject := false
	if app.Annotations != nil {
		prevInject = strings.EqualFold(strings.TrimSpace(app.Annotations[meshinagent.AnnotDecide]), "true")
	}
	if !prevInject && app.Spec.Settings != nil {
		prevInject = strings.EqualFold(strings.TrimSpace(app.Spec.Settings[meshinagent.AnnotDecide]), "true")
	}
	prevEdges := ""
	if app.Annotations != nil {
		prevEdges = strings.TrimSpace(app.Annotations[meshinagent.AnnotDecideEdges])
	}
	if prevEdges == "" && app.Spec.Settings != nil {
		prevEdges = strings.TrimSpace(app.Spec.Settings[meshinagent.AnnotDecideEdges])
	}

	meshinagent.ApplyDecide(app.Spec.Name, settings, meshinagent.DefaultRules(), appcfg.IsShared(app))

	desiredAnn := meshinagent.WriteDecideAnnotations(map[string]string{}, settings)
	needPatch := false
	curAnn := app.Annotations
	if curAnn == nil {
		curAnn = map[string]string{}
	}
	for _, k := range []string{
		meshinagent.AnnotDecide,
		meshinagent.AnnotDecideSource,
		meshinagent.AnnotDecideEdges,
		meshinagent.AnnotDecideRuleID,
	} {
		if strings.TrimSpace(curAnn[k]) != strings.TrimSpace(desiredAnn[k]) {
			needPatch = true
			break
		}
	}
	if !needPatch && app.Spec.Settings != nil {
		for _, k := range meshinagent.DecideSettingKeys() {
			if strings.TrimSpace(app.Spec.Settings[k]) != strings.TrimSpace(settings[k]) {
				needPatch = true
				break
			}
		}
	}
	if !needPatch {
		inject := strings.EqualFold(strings.TrimSpace(curAnn[meshinagent.AnnotDecide]), "true") ||
			strings.EqualFold(strings.TrimSpace(app.Spec.Settings[meshinagent.AnnotDecide]), "true")
		if err := r.syncCallerMeshAccess(ctx, app.Spec.Namespace, app.Spec.Name, inject); err != nil {
			klog.Errorf("syncSharedCallerDecide mesh access ns=%s: %v", app.Spec.Namespace, err)
			return err
		}
		return nil
	}

	appCopy := app.DeepCopy()
	if appCopy.Spec.Settings == nil {
		appCopy.Spec.Settings = map[string]string{}
	}
	for _, k := range meshinagent.DecideSettingKeys() {
		if v, ok := settings[k]; ok {
			appCopy.Spec.Settings[k] = v
		} else {
			delete(appCopy.Spec.Settings, k)
		}
	}
	if appCopy.Annotations == nil {
		appCopy.Annotations = map[string]string{}
	}
	appCopy.Annotations = meshinagent.WriteDecideAnnotations(appCopy.Annotations, settings)
	if err := r.Patch(ctx, appCopy, client.MergeFrom(app)); err != nil {
		klog.Errorf("syncSharedCallerDecide patch %s: %v", app.Name, err)
		return err
	}
	klog.Infof("syncSharedCallerDecide updated %s decide=%s edges=%s",
		app.Name, settings[meshinagent.AnnotDecide], settings[meshinagent.AnnotDecideEdges])

	inject := strings.EqualFold(strings.TrimSpace(settings[meshinagent.AnnotDecide]), "true")
	if err := r.syncCallerMeshAccess(ctx, app.Spec.Namespace, app.Spec.Name, inject); err != nil {
		klog.Errorf("syncSharedCallerDecide mesh access ns=%s: %v", app.Spec.Namespace, err)
		return err
	}
	edges := strings.TrimSpace(settings[meshinagent.AnnotDecideEdges])
	meshinagent.MaybeEnqueueAfterDecide(ctx, appCopy, prevInject, inject, prevEdges, edges, "")
	return nil
}

// syncCallerMeshAccess updates NS in-cluster-caller via OR across Applications in the
// namespace, clears stale NS linkerd inject, and syncs this app's workload template inject.
func (r *ApplicationReconciler) syncCallerMeshAccess(ctx context.Context, appNS, appName string, appDecide bool) error {
	nsEnable := appDecide
	if has, err := mesh.NamespaceHasDecideTrueCaller(ctx, r.Client, appNS, meshinagent.DeclaresSharedCaller); err != nil {
		return err
	} else if has {
		nsEnable = true
	}
	if err := mesh.EnsureCallerNamespaceMeshAccess(ctx, r.Client, appNS, nsEnable); err != nil {
		return err
	}
	// A browser entrance needs an authenticated inbound proxy even when
	// this application does not call a Shared service.
	if !appDecide && os.Getenv("TRAFFIC_ENTRY_UID") != "" && !strings.HasPrefix(appNS, "user-") && !strings.HasPrefix(appNS, "os-") {
		var a appv1alpha1.Application
		err := r.Get(ctx, client.ObjectKey{Name: appv1alpha1.AppResourceName(appName, appNS)}, &a)
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		appDecide = err == nil && a.DeletionTimestamp == nil && !a.Spec.IsSysApp && !appcfg.IsShared(&a) && a.Spec.Namespace == appNS && a.Spec.Owner != "" && len(a.Spec.Entrances) > 0
	}
	return mesh.EnsureCallerWorkloadLinkerdInject(ctx, r.Client, appNS, appName, appDecide)
}

func (r *ApplicationReconciler) getEntranceServiceAddress(ctx context.Context, deployment client.Object, isMultiApp bool) (map[string][]appv1alpha1.Entrance, error) {
	entrancesLabel := deployment.GetAnnotations()[constants.ApplicationEntrancesKey]
	entrancesMap := make(map[string][]appv1alpha1.Entrance)

	if len(entrancesLabel) == 0 {
		return entrancesMap, errors.New("invalid service address label")
	}
	klog.Infof("isMultiApp: %v", isMultiApp)
	var err error
	if isMultiApp {
		err = json.Unmarshal([]byte(entrancesLabel), &entrancesMap)
		if err != nil {
			klog.Infof("unmarshalMAp error=%v", err)
			return nil, err
		}
	} else {
		appName := deployment.GetLabels()[constants.ApplicationNameLabel]
		entrances := make([]appv1alpha1.Entrance, 0)
		err = json.Unmarshal([]byte(entrancesLabel), &entrances)
		if err != nil {
			klog.Infof("unmarshal error=%v", err)
			return nil, err
		}
		entrancesMap[appName] = entrances
	}

	// set default value and check if service exists
	for _, entrances := range entrancesMap {
		for i, e := range entrances {
			if e.AuthLevel == "" {
				entrances[i].AuthLevel = constants.AuthorizationLevelOfPrivate
			}
			if e.OpenMethod == "" {
				entrances[i].OpenMethod = "default"
			}
			objectKey := types.NamespacedName{Namespace: deployment.GetNamespace(), Name: e.Host}
			var svc corev1.Service
			if err = r.Get(ctx, objectKey, &svc); err == nil {
				if !checkPortOfService(&svc, e.Port) {
					return nil, fmt.Errorf("entrance: %s not found", e.Host)
				}
			} else {
				return nil, err
			}
		}
	}
	return entrancesMap, nil
}

func (r *ApplicationReconciler) getAppSettings(ctx context.Context, appName, appId, owner string, deployment client.Object,
	isMulti bool, entrances []appv1alpha1.Entrance) (settings map[string]string, sharedEntrances []appv1alpha1.Entrance) {
	settings = make(map[string]string)
	settings["source"] = api.Unknown.String()
	rawAppName := appName
	if deployment.GetLabels()[constants.ApplicationRawAppNameLabel] != "" {
		rawAppName = deployment.GetLabels()[constants.ApplicationRawAppNameLabel]
	}

	if chartSource, ok := deployment.GetAnnotations()[constants.ApplicationSourceLabel]; ok {
		settings["source"] = chartSource
	}

	if marketSource, ok := deployment.GetAnnotations()[constants.AppMarketSourceKey]; ok {
		settings["market_source"] = marketSource
	}

	if systemService, ok := deployment.GetLabels()[constants.ApplicationSystemServiceLabel]; ok {
		settings["system_service"] = systemService
	}

	titles := getAppTitle(deployment)
	settings["title"] = titles[appName]

	if target, ok := deployment.GetLabels()[constants.ApplicationTargetLabel]; ok {
		settings["target"] = target
	}

	versions := getAppVersion(deployment)
	settings["version"] = versions[appName]

	settings["clusterScoped"] = "false"
	settings["requiredGPU"] = deployment.GetAnnotations()[constants.ApplicationRequiredGPU]
	//clusterScoped, ok := deployment.GetAnnotations()[constants.ApplicationClusterScoped]
	//if ok && clusterScoped == "true" {
	//	settings["clusterScoped"] = "true"
	//}

	if defaultDomainAnnotation, ok := deployment.GetAnnotations()[constants.ApplicationDefaultThirdLevelDomain]; ok {
		var allDomainConfigs []appv1alpha1.DefaultThirdLevelDomainConfig
		err := json.Unmarshal([]byte(defaultDomainAnnotation), &allDomainConfigs)
		if err != nil {
			klog.Errorf("Failed to unmarshal default domain annotation err=%v", err)
		} else {
			var appDomainConfigs []appv1alpha1.DefaultThirdLevelDomainConfig
			for _, config := range allDomainConfigs {
				if config.AppName == appName {
					appDomainConfigs = append(appDomainConfigs, config)
				}
			}

			if len(appDomainConfigs) > 0 {
				domainConfigBytes, err := json.Marshal(appDomainConfigs)
				if err != nil {
					klog.Errorf("Failed to marshal domain configs err=%v", err)
				} else {
					settings["defaultThirdLevelDomainConfig"] = string(domainConfigBytes)
				}
			}
		}
	}

	// not sys applications.
	if !userspace.IsSysApp(rawAppName) {
		if appCfg, err := appcfg.GetAppInstallationConfig(appName, owner); err != nil {
			klog.Infof("Failed to get app configuration appName=%s owner=%s err=%v", appName, owner, err)
		} else {
			policyStr, err := getApplicationPolicy(appCfg.Policies, appCfg.Entrances)
			if err != nil {
				klog.Errorf("Failed to encode json err=%v", err)
			} else if len(policyStr) > 0 {
				settings[applicationSettingsPolicyKey] = policyStr
			}

			// set cluster-scoped info to settings
			if appCfg.AppScope.ClusterScoped {
				settings["clusterScoped"] = "true"
				if len(appCfg.AppScope.AppRef) > 0 {
					settings["clusterAppRef"] = strings.Join(appCfg.AppScope.AppRef, ",")
				}

				sharedEntrances = appCfg.SharedEntrances
			} else if appCfg.IsShared() {
				sharedEntrances = appCfg.SharedEntrances
			}
			if appCfg.NeedsSharedAccess {
				settings[meshinagent.SettingNeedsSharedAccess] = "true"
			}
			if appCfg.MobileSupported {
				settings["mobileSupported"] = "true"
			} else {
				settings["mobileSupported"] = "false"
			}

			if appCfg.OIDC.Enabled {
				// get oidc client id and secret created at installing
				var secret corev1.Secret
				err = r.Get(ctx,
					types.NamespacedName{Namespace: deployment.GetNamespace(), Name: constants.OIDCSecret},
					&secret)
				if err != nil {
					klog.Errorf("Failed to get app's oidc secret err=%v, app=%s, namespace=%s", err, appName, deployment.GetNamespace())
				} else {
					settings["oidc.client.id"] = string(secret.Data["id"])

					encryptSecret, err := utils.Pbkdf2Crypto(string(secret.Data["secret"]))
					if err != nil {
						klog.Error("encrypt secret error, ", err)
					}
					settings["oidc.client.secret"] = encryptSecret

					zone, err := kubesphere.GetUserZone(ctx, owner)
					if err != nil {
						klog.Error("get user zone error, ", err)
					} else {

						multiEntrance := len(appCfg.Entrances) > 1
						for i, e := range appCfg.Entrances {
							if e.Name == appCfg.OIDC.EntranceName {
								var appUrl string
								if multiEntrance {
									appUrl = fmt.Sprintf("https://%s%d.%s%s", appId, i, zone, appCfg.OIDC.RedirectUri)
								} else {
									appUrl = fmt.Sprintf("https://%s.%s%s", appId, zone, appCfg.OIDC.RedirectUri)
								}
								settings["oidc.client.redirect_uri"] = appUrl
							}
						}

					} // end of if get zone
				} // end of if get secret
			}
		}
	} else {
		// sys applications.
		type Policies struct {
			Policies []appcfg.Policy `json:"policies"`
		}
		applicationPoliciesFromAnnotation, ok := deployment.GetAnnotations()[constants.ApplicationPolicies]

		var policy Policies
		if ok {
			if isMulti {
				m := make(map[string]Policies)
				err := json.Unmarshal([]byte(applicationPoliciesFromAnnotation), &m)
				if err != nil {
					klog.Errorf("Failed to unmarshal applicationPoliciesFromAnnotation err=%v", err)
				}
				policy = m[appName]
			} else {
				err := json.Unmarshal([]byte(applicationPoliciesFromAnnotation), &policy)
				if err != nil {
					klog.Errorf("Failed to unmarshal applicationPoliciesFromAnnotation err=%v", err)
				}
			}
		}
		klog.Infof("applicationPoliciesFromAnnotation: %s", applicationPoliciesFromAnnotation)
		klog.Infof("policy: %#v", policy)

		// transform from Policy to AppPolicy
		var appPolicies []appcfg.AppPolicy
		for _, p := range policy.Policies {
			d, _ := time.ParseDuration(p.Duration)
			appPolicies = append(appPolicies, appcfg.AppPolicy{
				EntranceName: p.EntranceName,
				URIRegex:     p.URIRegex,
				Level:        p.Level,
				OneTime:      p.OneTime,
				Duration:     d,
			})
		}
		policyStr, err := getApplicationPolicy(appPolicies, entrances)
		if err != nil {
			klog.Errorf("Failed to encode json err=%v", err)
		} else if len(policyStr) > 0 {
			settings[applicationSettingsPolicyKey] = policyStr
		}
		settings["source"] = api.System.String()
		mobileSupported, ok := deployment.GetAnnotations()[constants.ApplicationMobileSupported]
		settings["mobileSupported"] = "false"
		if ok {
			settings["mobileSupported"] = mobileSupported
		}
	}

	return
}

func (r *ApplicationReconciler) clearHelmHistory(appname, namespace string) error {
	actionConfig, _, err := helm.InitConfig(r.Kubeconfig, namespace)
	if err != nil {
		return err
	}
	klog.Infof("clearHelmHistory: appname:%s, namespace:%s", appname, namespace)

	histClient := action.NewHistory(actionConfig)
	histClient.Max = 1
	_, err = histClient.Run(appname)
	klog.Infof("appname in clearHelmHistory: %v", appname)
	klog.Infof("err in clearHelmHistory: err=%v", err)

	if err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) {
			return nil
		}
		return err
	}

	return helm.UninstallCharts(actionConfig, appname)
}

func (r *ApplicationReconciler) getAppPorts(ctx context.Context, deployment client.Object, isMultiApp bool) (map[string][]appv1alpha1.ServicePort, error) {
	portsLabel := deployment.GetAnnotations()[constants.ApplicationPortsKey]
	portsMap := make(map[string][]appv1alpha1.ServicePort)
	if len(portsLabel) == 0 {
		return portsMap, errors.New("invalid service port")
	}
	var err error
	if isMultiApp {
		err = json.Unmarshal([]byte(portsLabel), &portsMap)
		if err != nil {
			klog.Errorf("unmarshal portMap err=%v", err)
			return nil, err
		}
	} else {
		appName := deployment.GetLabels()[constants.ApplicationNameLabel]
		ports := make([]appv1alpha1.ServicePort, 0)
		err = json.Unmarshal([]byte(portsLabel), &ports)
		if err != nil {
			klog.Errorf("unmarshal service port error=%v", err)
			return nil, err
		}
		portsMap[appName] = ports
	}
	return portsMap, nil
}

func (r *ApplicationReconciler) getAppTailScale(deployment client.Object) (*appv1alpha1.TailScale, error) {
	tailScale := appv1alpha1.TailScale{}
	tailScaleString := deployment.GetAnnotations()[constants.ApplicationTailScaleKey]
	if len(tailScaleString) == 0 {
		return nil, nil
	}
	err := json.Unmarshal([]byte(tailScaleString), &tailScale)
	if err != nil {
		return nil, err
	}
	return &tailScale, nil
}

func calAppState(status *appv1alpha1.ApplicationStatus) string {
	entranceLen := len(status.EntranceStatuses)
	klog.Infof("entranceLen: %v", entranceLen)
	if entranceLen == 0 {
		return "running"
	}
	for _, es := range status.EntranceStatuses {
		if es.State == appv1alpha1.EntranceStopped {
			return "stopped"
		}
		if es.State == appv1alpha1.EntranceNotReady {
			return "notReady"
		}
	}
	return "running"
}

func checkPortOfService(s *corev1.Service, port int32) bool {
	for _, p := range s.Spec.Ports {
		if p.Port == port {
			return true
		}
	}

	return false
}

func fmtAppName(name, namespace string) string {
	return appv1alpha1.AppResourceName(name, namespace)
}

func isApp(obs ...metav1.Object) bool {
	for _, o := range obs {

		if o.GetLabels() == nil {
			return false
		}

		if _, ok := o.GetLabels()[constants.ApplicationNameLabel]; !ok {
			return false
		}
	}
	return true
}

func isWorkflow(obs ...metav1.Object) bool {
	for _, o := range obs {

		if o.GetLabels() == nil {
			return false
		}

		if _, ok := o.GetLabels()[constants.WorkflowNameLabel]; !ok {
			return false
		}
	}
	return true
}

func getApplicationPolicy(policies []appcfg.AppPolicy, entrances []appv1alpha1.Entrance) (string, error) {
	subPolicy := make(map[string][]*applicationSettingsSubPolicy)

	for _, p := range policies {
		subPolicy[p.EntranceName] = append(subPolicy[p.EntranceName],
			&applicationSettingsSubPolicy{
				URI:      p.URIRegex,
				Policy:   p.Level,
				OneTime:  p.OneTime,
				Duration: int32(p.Duration / time.Second),
			})
	}

	policy := make(map[string]applicationSettingsPolicy)
	for _, e := range entrances {
		defaultPolicy := "system"
		sp := subPolicy[e.Name]
		if e.AuthLevel == constants.AuthorizationLevelOfPublic {
			defaultPolicy = constants.AuthorizationLevelOfPublic
		}
		policy[e.Name] = applicationSettingsPolicy{
			DefaultPolicy: defaultPolicy,
			OneTime:       false,
			Duration:      0,
			SubPolicies:   sp,
		}
	}

	policyStr, err := json.Marshal(policy)
	if err != nil {
		return "", err
	}
	return string(policyStr), nil
}

func getEntranceFromAnnotations(deployment client.Object) ([]appv1alpha1.Entrance, error) {
	entrancesLabel := deployment.GetAnnotations()[constants.ApplicationEntrancesKey]
	entrances := make([]appv1alpha1.Entrance, 0)

	if len(entrancesLabel) == 0 {
		return entrances, errors.New("invalid service address label")
	}

	if err := json.Unmarshal([]byte(entrancesLabel), &entrances); err != nil {
		return entrances, err
	}
	for i, e := range entrances {
		if e.OpenMethod == "" {
			entrances[i].OpenMethod = "default"
		}
	}

	return entrances, nil
}

func getAppName(deployment client.Object) []string {
	names := make([]string, 0)
	isMultiApp := deployment.GetLabels()[constants.ApplicationAppGroupLabel] == "true"
	if isMultiApp {
		apps := make(map[string]interface{})
		keys := deployment.GetAnnotations()[constants.ApplicationEntrancesKey]
		if keys == "" {
			klog.Infof("Application entrances label is empty")
			return nil
		}
		// multi-app in one deployment/statefulset, get all app names
		err := json.Unmarshal([]byte(keys), &apps)
		if err != nil {
			klog.Infof("Failed to unmarshal application entrances label err=%v", err)
			return nil
		}
		for k := range apps {
			names = append(names, k)
		}
		return names
	}
	name := deployment.GetLabels()[constants.ApplicationNameLabel]
	if name == "" {
		return nil
	}
	return []string{name}
}

func getAppIcon(deployment client.Object) map[string]string {
	ret := make(map[string]string)
	if deployment.GetLabels()[constants.ApplicationAppGroupLabel] == "true" {
		err := json.Unmarshal([]byte(deployment.GetAnnotations()[constants.ApplicationIconLabel]), &ret)
		if err != nil {
			klog.Infof("Failed to unmarshal application icon label err=%v", err)
		}
	} else {
		ret[deployment.GetLabels()[constants.ApplicationNameLabel]] = deployment.GetAnnotations()[constants.ApplicationIconLabel]
	}
	return ret
}

func getAppVersion(deployment client.Object) map[string]string {
	ret := make(map[string]string)
	if deployment.GetLabels()[constants.ApplicationAppGroupLabel] == "true" {
		err := json.Unmarshal([]byte(deployment.GetAnnotations()[constants.ApplicationVersionLabel]), &ret)
		if err != nil {
			klog.Infof("Failed to unmarshal application icon label err=%v", err)
		}
	} else {
		ret[deployment.GetLabels()[constants.ApplicationNameLabel]] = deployment.GetAnnotations()[constants.ApplicationVersionLabel]
	}
	return ret
}

func getAppTitle(deployment client.Object) map[string]string {
	ret := make(map[string]string)
	if deployment.GetLabels()[constants.ApplicationAppGroupLabel] == "true" {
		err := json.Unmarshal([]byte(deployment.GetAnnotations()[constants.ApplicationTitleLabel]), &ret)
		if err != nil {
			klog.Infof("Failed to unmarshal application icon label err=%v", err)
		}
	} else {
		ret[deployment.GetLabels()[constants.ApplicationNameLabel]] = deployment.GetAnnotations()[constants.ApplicationTitleLabel]
	}
	return ret
}
