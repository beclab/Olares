package routecontrol

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const routeRefresh = 30 * time.Second

type routeObservation func(context.Context, client.Client, GatewayRef, *srr.SharedRouteRegistry) srr.RouteTrafficObservation

// Spec changes advance generation. Authorization metadata and ownership can
// change without a new generation, so bind those separately to the object UID.
func routeBinding(r *srr.SharedRouteRegistry) string {
	raw, _ := json.Marshal(struct {
		UID                 types.UID
		Generation          int64
		Labels, Annotations map[string]string
		Owners              []metav1.OwnerReference
	}{r.UID, r.Generation, r.Labels, r.Annotations, r.OwnerReferences})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func routeReceipt(r *srr.SharedRouteRegistry, epoch string) string {
	binding := routeBinding(r)
	if epoch == "" {
		return binding
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(binding+"/"+epoch)))
}

func (r *SharedRouteReconciler) observation(ctx context.Context, c client.Client, gw GatewayRef, route *srr.SharedRouteRegistry) srr.RouteTrafficObservation {
	if r.observe != nil {
		return r.observe(ctx, c, gw, route)
	}
	o := route.Status.Traffic
	if o == nil || route.UID == "" || route.DeletionTimestamp != nil {
		return srr.RouteTrafficObservation{}
	}
	var epoch string
	if c != nil {
		root := &unstructured.Unstructured{}
		root.SetGroupVersionKind(platform.Resource.GroupVersion().WithKind("PlatformTrafficPolicy"))
		if err := c.Get(ctx, client.ObjectKey{Name: platform.Name}, root); err != nil {
			return srr.RouteTrafficObservation{}
		}
		var err error
		if epoch, err = platform.CompiledEpoch(root); err != nil {
			return srr.RouteTrafficObservation{}
		}
	}
	if o.Binding == routeReceipt(route, epoch) {
		if age := time.Since(o.CheckedAt.Time); age >= 0 && age < 2*routeRefresh {
			return *o
		}
	}
	return srr.RouteTrafficObservation{}
}

// inspectRouteTraffic only reads control-plane evidence. The Desktop probe
// remains in app-service and still exercises the gateway with its client key.
func inspectRouteTraffic(ctx context.Context, c client.Client, gw GatewayRef, route *srr.SharedRouteRegistry) srr.RouteTrafficObservation {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	o := srr.RouteTrafficObservation{Binding: routeReceipt(route, rules.Version()), CheckedAt: metav1.Now()}
	ns := backendNamespace(route)
	o.Backends = httpRouteMeshDependenciesReady(ctx, c, ns, route) == nil
	if !o.Backends {
		return o
	}
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: route.Spec.Upstream.ServiceName}, &svc); err != nil {
		return o
	}
	port, err := resolveServicePort(&svc, route.Spec.Upstream)
	if err != nil {
		return o
	}
	o.Receivers = routeReceiversReady(ctx, c, gw, route, &svc, port) == nil
	if isSettingsSaveEntrance(gw, route) {
		settings, err := readySettingsSaveBackend(ctx, c)
		o.Settings = err == nil && settings != nil
	}
	if o.Receivers {
		o.Serving = servingReadiness(ctx, c, gw, route, httpRouteName(route)) == nil
	}
	return o
}

// SetupTrafficObservations runs on the traffic controller after the SRR API
// becomes available. It has no write access to the desired route or private keys.
func SetupTrafficObservations(mgr ctrl.Manager, c client.Client) error {
	return ctrl.NewControllerManagedBy(mgr).Named("route-traffic-observation").
		WithOptions(controller.Options{MaxConcurrentReconciles: 4}).
		For(&srr.SharedRouteRegistry{}, builder.WithPredicates(predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
			return routeBinding(e.ObjectOld.(*srr.SharedRouteRegistry)) != routeBinding(e.ObjectNew.(*srr.SharedRouteRegistry))
		}})).
		Watches(&netv1.NetworkPolicy{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
			if obj.GetName() != catalog.NamespaceDenyIngress && obj.GetLabels()[catalog.ComponentLabel] != catalog.ReceiverComponent {
				return nil
			}
			var routes srr.SharedRouteRegistryList
			if err := mgr.GetCache().List(ctx, &routes); err != nil {
				ctrl.LoggerFrom(ctx).Error(err, "List routes after network policy change")
				return nil
			}
			var affected []reconcile.Request
			ns := obj.GetNamespace()
			for i := range routes.Items {
				r := &routes.Items[i]
				if ns == "os-framework" || ns == "os-gateway" || ns == backendNamespace(r) || ns == autheliaNSForSRR(r) {
					affected = append(affected, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(r)})
				}
			}
			return affected
		})).
		Complete(reconcile.Func(func(ctx context.Context, req reconcile.Request) (ctrl.Result, error) {
			var route srr.SharedRouteRegistry
			if err := c.Get(ctx, req.NamespacedName, &route); err != nil {
				return ctrl.Result{}, client.IgnoreNotFound(err)
			}
			if route.DeletionTimestamp != nil || route.Spec.RouteMode == srr.RouteModeDirect {
				return ctrl.Result{}, nil
			}
			now := inspectRouteTraffic(ctx, c, GatewayRef{}, &route)
			prev := route.Status.Traffic
			if prev != nil && prev.Binding == now.Binding && prev.Backends == now.Backends && prev.Receivers == now.Receivers && prev.Settings == now.Settings && prev.Serving == now.Serving {
				if remaining := routeRefresh - now.CheckedAt.Sub(prev.CheckedAt.Time); remaining > 0 && remaining <= routeRefresh {
					return ctrl.Result{RequeueAfter: remaining}, nil
				}
			}
			updated := route.DeepCopy()
			updated.Status.Traffic = &now
			err := c.Status().Patch(ctx, updated, client.MergeFromWithOptions(&route, client.MergeFromWithOptimisticLock{}))
			return ctrl.Result{RequeueAfter: routeRefresh}, err
		}))
}
