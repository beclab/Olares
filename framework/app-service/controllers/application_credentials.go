package controllers

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// syncCredentials publishes the declared credential requests on the Application.
// It reads the install record because an app can edit its own workload labels.
func (r *ApplicationReconciler) syncCredentials(ctx context.Context, app *appv1alpha1.Application) error {
	var am appv1alpha1.ApplicationManager
	err := r.Get(ctx, client.ObjectKey{Name: app.Name}, &am)
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	var want *appv1alpha1.CredentialAccess
	if err == nil {
		if want, err = credentialAccess(&am, app); err != nil {
			return err
		}
	}
	if want != nil {
		var ns corev1.Namespace
		err := r.Get(ctx, client.ObjectKey{Name: app.Spec.Namespace}, &ns)
		if client.IgnoreNotFound(err) != nil {
			return err
		}
		if err != nil || ns.UID == "" || ns.DeletionTimestamp != nil {
			want = nil
		} else {
			want.Installation = string(ns.UID)
		}
	}
	if equality.Semantic.DeepEqual(app.Spec.Credentials, want) {
		return nil
	}
	next := app.DeepCopy()
	next.Spec.Credentials = want
	if err := r.Patch(ctx, next, client.MergeFrom(app)); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("publish credential requests of %s: %w", app.Name, err)
	}
	return nil
}

func credentialAccess(am *appv1alpha1.ApplicationManager, app *appv1alpha1.Application) (*appv1alpha1.CredentialAccess, error) {
	if am.Spec.Config == "" || am.Spec.AppName != app.Spec.Name || am.Spec.AppNamespace != app.Spec.Namespace {
		return nil, nil
	}
	var cfg appcfg.ApplicationConfig
	if err := appcfg.GetAppConfig(am, &cfg); err != nil {
		return nil, fmt.Errorf("read install record %s: %w", am.Name, err)
	}
	if len(cfg.Credentials) == 0 || cfg.ServiceAccountName == nil || *cfg.ServiceAccountName == "" {
		return nil, nil
	}
	return &appv1alpha1.CredentialAccess{
		ServiceAccount: *cfg.ServiceAccountName,
		Owner:          am.Spec.AppOwner,
		Shared:         cfg.IsShared(),
		Requests:       cfg.Credentials,
	}, nil
}
