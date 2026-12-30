package controllers

import (
	"context"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appdatacleanup"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// AppDataCleanupReconciler retries Files cleanup records left by uninstall.
type AppDataCleanupReconciler struct {
	client.Client
	Kube kubernetes.Interface
}

func (r *AppDataCleanupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var cm corev1.ConfigMap
	if err := r.Get(ctx, req.NamespacedName, &cm); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if cm.Namespace != "os-framework" || cm.Name != appdatacleanup.Name(cm.Data["owner"], cm.Data["app"]) || cm.Labels["app.bytetrade.io/app-data-cleanup"] != "true" {
		return ctrl.Result{}, nil
	}
	rec := appdatacleanup.Record{
		Owner: cm.Data["owner"], App: cm.Data["app"], UID: cm.Data["uid"],
		Userspace: cm.Data["userspace"], Appcache: cm.Data["appcache"],
	}
	if err := appdatacleanup.Finish(ctx, r.Kube, rec); err != nil {
		klog.Errorf("app data cleanup retry failed owner=%s app=%s: %v", rec.Owner, rec.App, err)
		return ctrl.Result{RequeueAfter: time.Minute}, nil
	}
	return ctrl.Result{}, nil
}

func (r *AppDataCleanupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("app-data-cleanup").
		For(&corev1.ConfigMap{}).
		Complete(r)
}
