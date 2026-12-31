package routecontrol

import (
	"context"
	"errors"
	"os"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// SharedRouteReconciler turns each SharedRouteRegistry into an HTTPRoute (plus
// NetworkPolicy + ReferenceGrant) on the app-gateway, and records the outcome
// on SRR.status. The generated HTTPRoute is owned by the SRR so deleting the
// SRR garbage-collects the route and re-creates it on drift.
type SharedRouteReconciler struct {
	Client client.Client
	entry  client.Client
}

// Keep the original API failure when a nested identity check returns a
// generic rejection. Each observation belongs to one synchronous reconcile.
type entryObservation struct {
	client.Client
	retry error
}

func (c *entryObservation) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	err := c.Client.Get(ctx, key, obj, opts...)
	if err == nil || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return err
	}
	if apierrors.IsNotFound(err) {
		// A missing API endpoint is not proof that the named object was deleted.
		var status apierrors.APIStatus
		if errors.As(err, &status) && !apierrors.IsUnexpectedServerError(err) {
			if d := status.Status().Details; d != nil && d.Name == key.Name && key.Name != "" {
				return err
			}
		}
		err = access.InventoryError("entry lookup", nil)
	}
	c.retry = err
	return err
}

// Only the uncached entry client is used here. The controller-runtime
// informer reader doesn't implement pagination.
func (c *entryObservation) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	err := c.Client.List(ctx, list, opts...)
	if remaining := list.GetRemainingItemCount(); err == nil && (list.GetContinue() != "" || remaining != nil && *remaining != 0) {
		err = access.InventoryError("entry inventory", nil)
	}
	if err != nil && !apierrors.IsForbidden(err) && !apierrors.IsUnauthorized(err) {
		c.retry = err
	}
	return err
}

// Reconcile applies the route objects for one SRR.
func (r *SharedRouteReconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if r == nil || r.Client == nil {
		return reconcile.Result{}, nil
	}
	srr := &srrv1alpha1.SharedRouteRegistry{}
	if err := r.Client.Get(ctx, req.NamespacedName, srr); err != nil {
		// Deleted: owner-ref GC removes the HTTPRoute; the shared NP/RG are
		// reclaimed when sibling SRRs reconcile.
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}

	if r.entry != nil && systemRegistry(srr) {
		var live srrv1alpha1.SharedRouteRegistry
		if err := r.entry.Get(ctx, req.NamespacedName, &live); err != nil {
			return reconcile.Result{}, client.IgnoreNotFound(err)
		}
		return reconcileSystemEntry(ctx, r.entry, &live)
	}

	if r.entry != nil && srr.Spec.EntranceClass == srrv1alpha1.EntranceClassApplication && applicationNamespace(srr.Namespace) {
		var ns core.Namespace
		if err := r.entry.Get(ctx, client.ObjectKey{Name: srr.Namespace}, &ns); err != nil {
			return reconcile.Result{}, err
		}
		var live srrv1alpha1.SharedRouteRegistry
		if err := r.entry.Get(ctx, req.NamespacedName, &live); err != nil {
			return reconcile.Result{}, client.IgnoreNotFound(err)
		}
		return reconcileApplication(ctx, r.entry, &ns, &live)
	}
	res, rerr := ReconcileSharedRoute(ctx, r.Client, GatewayRef{}, srr)
	if rerr != nil {
		klog.Warningf("reconcile shared route %s/%s failed: %v", srr.Namespace, srr.Name, rerr)
		res = ReconcileResult{
			Status:  metav1.ConditionFalse,
			Reason:  ReasonRouteApplyFailed,
			Message: rerr.Error(),
		}
	}
	if statusErr := UpdateSRRStatus(ctx, r.Client, srr, res); statusErr != nil {
		klog.Warningf("update SRR status %s/%s failed: %v", srr.Namespace, srr.Name, statusErr)
	}
	return reconcile.Result{}, rerr
}

// SetupWithManager registers the reconciler against SharedRouteRegistry and the
// HTTPRoutes it owns (drift self-heal).
func (r *SharedRouteReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r == nil {
		return nil
	}
	if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	if os.Getenv("TRAFFIC_ENTRY_MTLS") == "true" {
		live, err := client.New(mgr.GetConfig(), client.Options{Scheme: mgr.GetScheme(), Mapper: mgr.GetRESTMapper()})
		if err != nil {
			return err
		}
		r.entry = live
		if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			RunPrivateBootstrap(ctx, live)
			return nil
		})); err != nil {
			return err
		}
		if err := setupSystemEntries(mgr, live); err != nil {
			return err
		}
	}
	ownedRoute := &unstructured.Unstructured{}
	ownedRoute.SetGroupVersionKind(schema.GroupVersionKind{
		Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute",
	})
	return ctrl.NewControllerManagedBy(mgr).
		Named("shared-route").
		For(&srrv1alpha1.SharedRouteRegistry{}).
		Owns(ownedRoute).
		Complete(r)
}
