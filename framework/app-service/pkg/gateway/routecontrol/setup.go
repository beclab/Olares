package routecontrol

import (
	"context"
	"errors"
	"k8s.io/klog/v2"
	"time"

	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

// SharedRouteReconciler turns each SharedRouteRegistry into an HTTPRoute (plus
// ReferenceGrant) on the app-gateway, and records the outcome
// on SRR.status. The generated HTTPRoute is owned by the SRR so deleting the
// SRR garbage-collects the route and re-creates it on drift.
type SharedRouteReconciler struct {
	Client          client.Client
	ReadinessReader client.Reader
	desktopProbe    func(context.Context, client.Reader, *srrv1alpha1.SharedRouteRegistry) error
}

// Reconcile applies the route objects for one SRR.
func (r *SharedRouteReconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if r == nil || r.Client == nil {
		return reconcile.Result{}, nil
	}
	srr := &srrv1alpha1.SharedRouteRegistry{}
	if err := r.Client.Get(ctx, req.NamespacedName, srr); err != nil {
		if apierrors.IsNotFound(err) {
			// Cross-namespace ReferenceGrants outlive their source route.
			return reconcile.Result{}, errors.Join(reconcileEntryPatch(ctx, r.Client, GatewayRef{}, req.NamespacedName, nil), pruneBackendGrants(ctx, r.Client, req.NamespacedName, ""), reconcileSettingsSaveGrant(ctx, r.Client, req.NamespacedName, false))
		}
		return reconcile.Result{}, err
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
	var retry time.Duration
	if rerr == nil {
		switch res.Reason {
		case ReasonAwaitingDataPlane:
			retry = 5 * time.Second
		case ReasonBackendMissing, ReasonInvalidSpec:
			// A newly provisioned tenant may publish the registry before its
			// Service exists. There is no owned HTTPRoute to wake this controller.
			retry = 30 * time.Second
		}
	}
	if rerr == nil && res.HTTPRouteName != "" {
		if err := r.servingReadiness(ctx, srr, res.HTTPRouteName); err != nil {
			res.Status, res.Reason, res.Message = metav1.ConditionFalse, ReasonAwaitingDataPlane, err.Error()
			retry = 5 * time.Second
		} else {
			res.Message = "Entry route and current mesh endpoints are ready"
			if isSystemDesktopRoute(srr) {
				res.Reason = ReasonDesktopEntryAuthorizationReady
				res.Message = "Entry anonymous authorization probes and current mesh endpoints are ready"
			}
			if gateway.IsSystemWizardRoute(srr) {
				res.Reason = gateway.WizardEntryReadyReason
				res.Message = "Wizard Entry and tenant authentication endpoints are ready"
			}
			// Endpoint changes need not modify the owned Route.
			retry = 30 * time.Second
		}
	}
	if aliasErr := reconcileSharedAlias(ctx, r.Client, GatewayRef{}, srr, rerr == nil && res.Status == metav1.ConditionTrue && res.HTTPRouteName != ""); aliasErr != nil {
		klog.Warningf("reconcile workload alias for %s/%s: %v", srr.Namespace, srr.Name, aliasErr)
		if err := setSharedAliasReady(ctx, r.Client, srr, false); err != nil {
			klog.Warningf("withdraw workload alias DNS readiness for %s/%s: %v", srr.Namespace, srr.Name, err)
		}
		if rerr == nil {
			rerr = aliasErr
		}
	}
	if statusErr := UpdateSRRStatus(ctx, r.Client, srr, res); statusErr != nil {
		klog.Warningf("update SRR status %s/%s failed: %v", srr.Namespace, srr.Name, statusErr)
		if rerr == nil {
			rerr = statusErr
		}
	}
	return reconcile.Result{RequeueAfter: retry}, rerr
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
	if r.ReadinessReader == nil {
		r.ReadinessReader = mgr.GetAPIReader()
	}
	ownedRoute := &unstructured.Unstructured{}
	ownedRoute.SetGroupVersionKind(schema.GroupVersionKind{
		Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute",
	})
	patchType := &unstructured.Unstructured{}
	patchType.SetGroupVersionKind(entryPatchGVK)
	return ctrl.NewControllerManagedBy(mgr).
		Named("shared-route").
		For(&srrv1alpha1.SharedRouteRegistry{}).
		Owns(ownedRoute).
		Watches(patchType, handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
			key := entryPatchSource(obj)
			if key.Name == "" || key.Namespace == "" || obj.GetNamespace() != defaultGatewayNS || obj.GetName() != entryPatchObject(GatewayRef{}, key).GetName() {
				return nil
			}
			return []reconcile.Request{{NamespacedName: key}}
		})).
		Watches(&netv1.NetworkPolicy{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
			if obj.GetLabels()[catalog.ComponentLabel] != catalog.ReceiverComponent && obj.GetName() != "olares-namespace-default-deny-ingress" {
				return nil
			}
			return r.transportReconcileRequests(ctx, map[string]string{obj.GetNamespace(): ""})
		})).
		Complete(r)
}

func (r *SharedRouteReconciler) transportReconcileRequests(ctx context.Context, namespaces map[string]string) []reconcile.Request {
	if len(namespaces) == 0 {
		return nil
	}
	var routes srrv1alpha1.SharedRouteRegistryList
	if err := r.Client.List(ctx, &routes); err != nil {
		klog.ErrorS(err, "List routes after HTTP mesh transport change")
		return nil
	}
	var requests []reconcile.Request
	for i := range routes.Items {
		route := &routes.Items[i]
		_, backend := namespaces[backendNamespace(route)]
		_, proxy := namespaces[autheliaNSForSRR(route)]
		_, auth := namespaces["os-framework"]
		if backend || proxy || auth {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(route)})
		}
	}
	return requests
}
