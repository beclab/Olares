package controllers

import (
	"context"
	"fmt"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	unstructuredv1 "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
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
	controllerName = "security-controller"
)

// SecurityReconciler represents a reconciler for managing security
type SecurityReconciler struct {
	client.Client
	Scheme        *runtime.Scheme
	Logger        *logr.Logger
	DynamicClient dynamic.Interface
}

var loggerKey struct{}

// SetupWithManager sets up the SecurityReconciler with the provided controller manager
func (r *SecurityReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	if r.Logger == nil {
		l := ctrl.Log.WithName("controllers").WithName(controllerName)
		r.Logger = &l
	}
	c, err := ctrl.NewControllerManagedBy(mgr).
		Named(controllerName).
		For(&corev1.Namespace{}).
		Build(r)

	if err != nil {
		return err
	}

	watches := []client.Object{
		&appsv1.Deployment{},
		&appsv1.StatefulSet{},
	}

	// watch the object installed by app-installer
	for _, w := range watches {
		if err = r.addWatch(ctx, c, mgr, w); err != nil {
			return err
		}
	}

	if _, err := mgr.GetRESTMapper().RESTMapping(schema.GroupKind{Group: "apps.kubeblocks.io", Kind: "Cluster"}, "v1"); err == nil {
		if err = r.addCronWorkflowWatch(ctx, c, mgr); err != nil {
			return err
		}
	} else {
		r.Logger.Info("CronWorkflow CRD not installed, skip adding watch")
	}
	return nil
}

func (r *SecurityReconciler) addCronWorkflowWatch(ctx context.Context, c controller.Controller, mgr ctrl.Manager) error {
	u := &unstructuredv1.Unstructured{}
	u.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   "apps.kubeblocks.io",
		Version: "v1",
		Kind:    "Cluster",
	})

	return c.Watch(source.Kind(
		mgr.GetCache(),
		u,
		handler.TypedEnqueueRequestsFromMapFunc(
			func(ctx context.Context, h *unstructuredv1.Unstructured) []reconcile.Request {
				return []reconcile.Request{{NamespacedName: types.NamespacedName{
					Name: h.GetNamespace(),
				}}}
			}),
	))
}

func (r *SecurityReconciler) addWatch(ctx context.Context, c controller.Controller, mgr ctrl.Manager, watchedObject client.Object) error {
	return c.Watch(source.Kind(
		mgr.GetCache(),
		watchedObject,
		handler.EnqueueRequestsFromMapFunc(
			func(ctx context.Context, h client.Object) []reconcile.Request {
				if _, ok := h.(*corev1.Namespace); ok {
					return []reconcile.Request{{NamespacedName: types.NamespacedName{
						Name: h.GetName(),
					}}}
				}

				return []reconcile.Request{{NamespacedName: types.NamespacedName{
					Name: h.GetNamespace(),
				}}}
			}),
		predicate.Funcs{
			UpdateFunc: func(e event.UpdateEvent) bool {
				return isApp(e.ObjectNew, e.ObjectOld) || isWorkflow(e.ObjectNew, e.ObjectOld)
			},
			CreateFunc: func(e event.CreateEvent) bool {
				return isApp(e.Object) || isWorkflow(e.Object)
			},
			DeleteFunc: func(e event.DeleteEvent) bool {
				return isApp(e.Object) || isWorkflow(e.Object)
			},
		}))
}

// Reconcile implements the reconciliation loop for the SecurityReconciler
func (r *SecurityReconciler) Reconcile(rootCtx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := r.Logger.WithValues("namespace", req.NamespacedName)
	ctx := context.WithValue(rootCtx, loggerKey, logger)

	namespace := &corev1.Namespace{}
	if err := r.Get(ctx, req.NamespacedName, namespace); err != nil {
		logger.Error(err, "Failed to get namespace")
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	logger.Info("namespace reconcile request")

	if namespace.ObjectMeta.DeletionTimestamp.IsZero() {
		// Reconcile the traffic group and workload-derived ownership labels before policies.
		if err := r.reconcileNamespaceLabels(ctx, namespace); err != nil {
			if apierrors.IsConflict(err) {
				logger.Info("Conflict while update namespace labels.")
				return ctrl.Result{Requeue: true}, nil
			}
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

func (r *SecurityReconciler) reconcileNamespaceLabels(ctx context.Context, ns *corev1.Namespace) error {
	logger := ctx.Value(loggerKey).(logr.Logger)
	updated := false
	if ns.Labels == nil {
		ns.Labels = make(map[string]string)
	}

	if security.IsOSSystemNamespace(ns.Name) ||
		security.IsUnderLayerNamespace(ns.Name) ||
		security.IsOSGpuNamespace(ns.Name) {
		// make underlay namespaces can access other namespaces' network
		// especially for prometheus exporters
		if label, ok := ns.Labels[security.NamespaceTypeLabel]; !ok || label != security.System {
			ns.Labels[security.NamespaceTypeLabel] = security.System
			updated = true
		}
	} else if security.IsOSNetworkNamespace(ns.Name) {
		// make os network namespace can access other namespaces' network
		if label, ok := ns.Labels[security.NamespaceTypeLabel]; !ok || label != security.Network {
			ns.Labels[security.NamespaceTypeLabel] = security.Network
			updated = true
		}
	} else if security.IsOSProtectedNamespace(ns.Name) {
		// make os protected namespace can access other namespaces' network
		if label, ok := ns.Labels[security.NamespaceTypeLabel]; !ok || label != security.Protected {
			ns.Labels[security.NamespaceTypeLabel] = security.Protected
			updated = true
		}
	} else if ok, owner := security.IsUserInternalNamespaces(ns.Name); ok {
		// only user-system-<owner> namespace can access other namespaces' network
		if security.IsUserSystemNamespaces(ns.Name) {
			if label, ok := ns.Labels[security.NamespaceTypeLabel]; !ok || label != security.Internal {
				ns.Labels[security.NamespaceTypeLabel] = security.Internal
				updated = true
			}
		}

		if security.IsUserSpaceNamespaces(ns.Name) {
			if label, ok := ns.Labels[security.NamespaceTypeLabel]; !ok || label != security.UserSpace {
				ns.Labels[security.NamespaceTypeLabel] = security.UserSpace
				updated = true
			}
		}

		if label, ok := ns.Labels[security.NamespaceOwnerLabel]; !ok || label != owner {
			ns.Labels[security.NamespaceOwnerLabel] = owner
			updated = true
		}
	} else if v, ok := ns.Labels[constants.AppSharedLabel]; ok && v == constants.AppSharedTrue {
		// Shared namespace fast path.
		//
		// The install handler explicitly stamps:
		//   - app.bytetrade.io/shared=true
		//   - bytetrade.io/ns-owner=<admin>
		// so we MUST NOT fall through to the generic findOwnerOfNamespace
		// branch below — that branch reverse-engineers ownership from
		// deployment labels, and during the install boot-up window the
		// deployment label patch may not have landed yet, which would
		// then wipe the ns-owner label we just set and drop the namespace
		// back into the "others-np" deny-all bucket on every reconcile.
		//
		// v3+per-user namespaces do NOT carry the shared label and are
		// handled by the regular per-user owner branch below.
		//
		// Belt-and-suspenders: if ns-owner is somehow missing (legacy
		// installs, manual edits), reconstruct it from the
		// ApplicationManager list using the deterministic
		// SharedAppNamespace(app) ↔ AM mapping.
		if _, exists := ns.Labels[security.NamespaceOwnerLabel]; !exists {
			owner, err := kubesphere.GetClusterOwner(ctx)
			if err != nil {
				logger.Info("Failed to get cluster owner", "err", err)
			} else {
				ns.Labels[security.NamespaceOwnerLabel] = owner
				updated = true
			}
		}

		if label, ok := ns.Labels[security.NamespaceSharedLabel]; !ok || label != "true" {
			ns.Labels[security.NamespaceSharedLabel] = "true"
			updated = true
		}
	} else {
		owner, internal, system, shared, isMiddleware, err := r.findOwnerOfNamespace(ctx, ns)
		if err != nil {
			klog.Errorf("Failed to find owner of namespace %s: %v", ns.Name, err)
			return err
		}

		logger.Info("find owner of namespace", "namespace", ns.Name, "owner", owner, "internal", internal, "system", system, "shared", shared)

		if owner != "" {

			if label, ok := ns.Labels[security.NamespaceOwnerLabel]; !ok || label != owner {
				ns.Labels[security.NamespaceOwnerLabel] = owner
				switch {
				case internal:
					ns.Labels[security.NamespaceTypeLabel] = security.Internal
				}
				updated = true
			}
		} else {
			// remove owner label
			if _, ok := ns.Labels[security.NamespaceOwnerLabel]; ok {
				delete(ns.Labels, security.NamespaceOwnerLabel)
				updated = true
			}
		}
		if system {
			ns.Labels[security.NamespaceTypeLabel] = security.System
			updated = true
		}

		if shared {
			if label, ok := ns.Labels[security.NamespaceSharedLabel]; !ok || label != "true" {
				ns.Labels[security.NamespaceSharedLabel] = "true"
				updated = true
			}
		} else {
			if _, ok := ns.Labels[security.NamespaceSharedLabel]; ok {
				delete(ns.Labels, security.NamespaceSharedLabel)
				updated = true
			}
		}
		// set middleware namespace label
		if isMiddleware {
			if label, ok := ns.Labels[security.NamespaceMiddlewareLabel]; !ok || label != "true" {
				ns.Labels[security.NamespaceMiddlewareLabel] = "true"
				updated = true
			}
		} else {
			if _, ok := ns.Labels[security.NamespaceMiddlewareLabel]; ok {
				delete(ns.Labels, security.NamespaceMiddlewareLabel)
				updated = true
			}
		}

	}
	if security.LabelNamespaceTrafficGroup(ns) {
		updated = true
	}

	if updated {
		logger.Info("Update labels of namespace")
		err := r.Update(ctx, ns)
		if err != nil {
			return err
		}
	}

	return nil
}

func (r *SecurityReconciler) findOwnerOfNamespace(ctx context.Context, ns *corev1.Namespace) (owner string, internal, system, shared, isMiddleware bool, err error) {
	appIsInternal := func(labels map[string]string, owner string) (internal, system, shared, isMiddleware bool, err error) {
		appName, ok := labels[constants.ApplicationNameLabel]
		if ok && appName != "" {
			appNamespace := fmt.Sprintf("%s-%s", appName, owner)
			//mgr, err := r.getAppMgrInNs(appNamespace, owner)
			mgr, err := r.getAppMgrByAppNameAndOwner(appName, owner)
			if err != nil {
				r.Logger.Error(err, "Failed to get app mgr in namespace", "namespace", ns.Name, "owner", owner)
				return false, false, false, false, err
			}

			if mgr != nil {
				var cfg appcfg.ApplicationConfig
				err = appcfg.GetAppConfig(mgr, &cfg)
				if err != nil {
					r.Logger.Error(err, "Failed to get app config for app", "app", appName)
					return false, false, false, false, err
				}
				if cfg.IsMiddleware() {
					isMiddleware = true
				}

				system = cfg.AppScope.ClusterScoped && cfg.AppScope.SystemService
				shared := false
				for _, chart := range cfg.SubCharts {
					if appcfg.ChartNamespace(&chart, owner) == ns.Name {
						if cfg.APIVersion == appcfg.V2 {
							if !chart.Shared {
								// V2: if the namespace is not cluster scoped, it cannot be considered as system app
								system = false
							} else {
								shared = true
							}
						}

						break
					}
				}

				return cfg.Internal, system, shared, isMiddleware, nil
			} // end of mgr != nil

			klog.Infof("App manager not found in namespace %s for owner %s", appNamespace, owner)
		}

		return false, false, false, false, nil
	}

	// get deployments installed by app installer
	var deployemnts appsv1.DeploymentList

	if err := r.List(ctx, &deployemnts, client.InNamespace(ns.Name)); err == nil {
		for _, d := range deployemnts.Items {
			if d.GetLabels() == nil {
				continue
			}

			owner, ok := d.GetLabels()[constants.ApplicationOwnerLabel]
			if ok && owner != "" {
				runAsInternal, system, shared, isMiddleware, err := appIsInternal(d.GetLabels(), owner)
				if err != nil {
					return "", false, false, false, false, err
				}
				return owner, runAsInternal, system, shared, isMiddleware, nil
			}
		} // end loop deployment.Items
	}

	// try to get statefulset
	var statefulSets appsv1.StatefulSetList
	if err := r.List(ctx, &statefulSets, client.InNamespace(ns.Name)); err == nil {
		for _, d := range statefulSets.Items {
			if d.GetLabels() == nil {
				continue
			}

			owner, ok := d.GetLabels()[constants.ApplicationOwnerLabel]
			if ok && owner != "" {
				runAsInternal, system, shared, isMiddleware, err := appIsInternal(d.GetLabels(), owner)
				if err != nil {
					return "", false, false, false, false, err
				}
				return owner, runAsInternal, system, shared, isMiddleware, nil
			}
		} // end loop sts.Items
	}

	// try to get argo workflow
	gvr := schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "cronworkflows",
	}

	if workflows, err := r.DynamicClient.Resource(gvr).Namespace(ns.Name).List(ctx, metav1.ListOptions{}); err == nil {
		for _, w := range workflows.Items {
			if w.GetLabels() == nil {
				continue
			}

			owner, ok := w.GetLabels()[constants.WorkflowOwnerLabel]
			if ok && owner != "" {
				runAsInternal, system, shared, _, err := appIsInternal(w.GetLabels(), owner)
				if err != nil {
					return "", false, false, false, false, err
				}
				return owner, runAsInternal, system, shared, isMiddleware, nil
			}
		}
	}

	gvr = schema.GroupVersionResource{
		Group:    "apps.kubeblocks.io",
		Version:  "v1",
		Resource: "clusters",
	}
	if middlewares, err := r.DynamicClient.Resource(gvr).Namespace(ns.Name).List(ctx, metav1.ListOptions{}); err == nil {
		for _, w := range middlewares.Items {
			if w.GetLabels() == nil {
				continue
			}

			owner, ok := w.GetLabels()[constants.ApplicationOwnerLabel]
			if ok && owner != "" {
				runAsInternal, system, shared, isMiddleware, err := appIsInternal(w.GetLabels(), owner)
				if err != nil {
					return "", false, false, false, false, err
				}
				return owner, runAsInternal, system, shared, isMiddleware, nil
			}
		}
	}

	klog.Infof("No owner found in workload for namespace %s", ns.Name)
	if appName, ok := ns.Labels[constants.ApplicationNameLabel]; ok && appName != "" {
		// if the namespace is labeled with application name,
		// find the application manager from the one of user
		var appMgrs v1alpha1.ApplicationManagerList
		if err := r.List(ctx, &appMgrs); err == nil {
			for _, appMgr := range appMgrs.Items {
				if appMgr.Spec.AppName == appName {
					owner := appMgr.Spec.AppOwner
					runAsInternal, system, shared, isMiddleware, err := appIsInternal(ns.Labels, owner)
					if err != nil {
						klog.Errorf("Failed to get app manager %s in namespace %s: %v", appMgr.Name, ns.Name, err)
						return "", false, false, false, false, err
					}

					// should not return the owner, it should be the shared namespace
					return "", runAsInternal, system, shared, isMiddleware, nil
				}
			}
		}
	}

	klog.Infof("No owner found in namespace %s", ns.Name)
	return "", false, false, false, isMiddleware, nil
}

func (r *SecurityReconciler) getAppMgrByAppNameAndOwner(appName, owner string) (*v1alpha1.ApplicationManager, error) {
	var amList v1alpha1.ApplicationManagerList
	err := r.List(context.TODO(), &amList)
	if err != nil {
		return nil, err
	}
	for _, am := range amList.Items {
		if am.Spec.AppName == appName && am.Spec.AppOwner == owner {
			return &am, nil
		}
	}
	return nil, nil
}

// findV3SharedAppOwner reconstructs the install-time admin owner of a v3 /
// shared-app namespace from the cluster's ApplicationManager list. It is a
// recovery path only — under normal flow the install handler stamps the
// ns-owner label directly on the namespace and this helper is never called.
//
// Match rule: an AM is the owner of `nsName` iff it is itself flagged as a
// shared app (AppScopeLabel=shared) AND its deterministic shared namespace
// SharedAppNamespace(am.Spec.AppName) equals `nsName`. Returns "" (no error)
// when no AM matches so the caller can treat it as a no-op.
func (r *SecurityReconciler) findV3SharedAppOwner(ctx context.Context, nsName string) (string, error) {
	var amList v1alpha1.ApplicationManagerList
	if err := r.List(ctx, &amList); err != nil {
		return "", err
	}
	for i := range amList.Items {
		am := &amList.Items[i]
		if !appcfg.IsShared(am) {
			continue
		}
		if apputils.SharedAppNamespace(am.Spec.AppName) == nsName {
			return am.Spec.AppOwner, nil
		}
	}
	return "", nil
}

func getAppNameFromNPName(ns string, owner string) string {
	if !strings.HasPrefix(ns, "user-space") &&
		!strings.HasPrefix(ns, "user-system") &&
		strings.HasSuffix(ns, "-"+owner) {
		return ns[:len(ns)-len(owner)-1]
	}
	return ""
}
