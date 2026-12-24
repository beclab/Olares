package routecontrol

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// SharedRouteReconciler turns each SharedRouteRegistry into an HTTPRoute (plus
// ReferenceGrant) on the app-gateway, and records the outcome
// on SRR.status. The generated HTTPRoute is owned by the SRR so deleting the
// SRR garbage-collects the route and re-creates it on drift.
type SharedRouteReconciler struct {
	Client client.Client
}

// Reconcile applies the route objects for one SRR.
func (r *SharedRouteReconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if r == nil || r.Client == nil {
		return reconcile.Result{}, nil
	}
	srr := &srrv1alpha1.SharedRouteRegistry{}
	if err := r.Client.Get(ctx, req.NamespacedName, srr); err != nil {
		// The executor observes SRR deletion independently of HTTPRoute GC.
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}

	var res ReconcileResult
	var rerr error
	result := reconcile.Result{}
	pin, enabled := os.LookupEnv("TRAFFIC_ENTRY_UID")
	if enabled && (srr.Spec.EntranceClass != "" && srr.Spec.EntranceClass != srrv1alpha1.EntranceClassShared || srr.Labels["gateway.olares.io/system-plane"] == "true") {
		res, rerr = reconcileEntry(ctx, r.Client, srr, types.UID(pin))
		result.RequeueAfter = 15 * time.Second
	} else if enabled {
		res, rerr = reconcileMeshedShared(ctx, r.Client, srr, types.UID(pin))
		result.RequeueAfter = 15 * time.Second
		if res.Status != metav1.ConditionTrue {
			result.RequeueAfter = 3 * time.Second
		}
	} else {
		res, rerr = ReconcileSharedRoute(ctx, r.Client, GatewayRef{}, srr)
	}
	if rerr != nil {
		// Do not advertise a previously accepted route as unavailable solely
		// because a control-plane read or write must be retried.
		if enabled && (res.Status == metav1.ConditionUnknown || access.RetryableAPIError(rerr)) {
			return reconcile.Result{}, rerr
		}
		klog.Warningf("reconcile shared route %s/%s failed (%T)", srr.Namespace, srr.Name, rerr)
		res = ReconcileResult{
			Status:  metav1.ConditionFalse,
			Reason:  ReasonRouteApplyFailed,
			Message: "Route dependencies or publication failed",
		}
	}
	if result.RequeueAfter == 0 && rerr == nil && res.Status == metav1.ConditionTrue && srr.Spec.RouteMode != srrv1alpha1.RouteModeDirect {
		if !routeNetworkReady(ctx, r.Client, srr) {
			res.Status = metav1.ConditionFalse
			res.Reason = "NetworkPolicyPending"
			res.Message = "Waiting for the current backend network policies"
			result.RequeueAfter = 2 * time.Second
		} else {
			result.RequeueAfter = 30 * time.Second
		}
	}
	if statusErr := UpdateSRRStatus(ctx, r.Client, srr, res); statusErr != nil {
		return reconcile.Result{}, statusErr
	}
	if enabled && (apierrors.IsNotFound(rerr) || apierrors.IsForbidden(rerr)) {
		// Dependencies can appear without an SRR event. Honor the bounded
		// retry interval even after a long outage (errors override RequeueAfter).
		return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
	}
	return result, rerr
}

// SetupWithManager registers the reconciler against SharedRouteRegistry and the
// HTTPRoutes it owns (drift self-heal).
func (r *SharedRouteReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r == nil {
		return nil
	}
	if _, enabled := os.LookupEnv("TRAFFIC_ENTRY_UID"); enabled {
		// Identity, policy acceptance and withdrawal must use live reads.
		c, err := client.New(mgr.GetConfig(), client.Options{Scheme: mgr.GetScheme(), Mapper: mgr.GetRESTMapper()})
		if err != nil {
			return err
		}
		r.Client = c
		if err := setupSystemEntries(mgr, c); err != nil {
			return err
		}
	} else if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	ownedRoute := &unstructured.Unstructured{}
	ownedRoute.SetGroupVersionKind(schema.GroupVersionKind{
		Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute",
	})
	builder := ctrl.NewControllerManagedBy(mgr).
		Named("shared-route").
		For(&srrv1alpha1.SharedRouteRegistry{}).
		Owns(ownedRoute)
	if _, enabled := os.LookupEnv("TRAFFIC_ENTRY_UID"); enabled {
		grant := new(unstructured.Unstructured)
		grant.SetGroupVersionKind(referenceGrantGVK)
		builder.Watches(grant, handler.EnqueueRequestsFromMapFunc(entryGrantRequests))
	}
	return builder.Complete(r)
}

// Grant creation, replacement and withdrawal must wake existing registries,
// including those in workqueue backoff. This hint never authorizes a route.
func entryGrantRequests(ctx context.Context, obj client.Object) []reconcile.Request {
	refs := obj.GetOwnerReferences()
	if obj.GetNamespace() != authNamespace || len(refs) != 1 || refs[0].APIVersion != "v1" || refs[0].Kind != "Namespace" || refs[0].UID == "" {
		return nil
	}
	ns := refs[0].Name
	prefix := "app-"
	switch obj.GetName() {
	case "entry-auth-" + ns:
		if requests := wizardGrantRequests(ctx, obj); len(requests) > 0 {
			// System bindings predate the Registry field. A restored grant
			// must wake Auth and Desktop too, even after a long outage.
			for name := range systems {
				if name != wizardEntry {
					requests = append(requests, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: name}})
				}
			}
			return requests
		}
	case "entry-jwks-" + ns:
		prefix = "shared-"
	default:
		return nil
	}
	var requests []reconcile.Request
	for key, raw := range obj.GetAnnotations() {
		var b EntryBinding
		if strings.HasPrefix(key, access.Group+"/") && json.Unmarshal([]byte(raw), &b) == nil && b.NamespaceUID == refs[0].UID && b.GrantUID == obj.GetUID() && strings.HasPrefix(b.Registry, prefix) {
			requests = append(requests, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: b.Registry}})
		}
	}
	return requests
}

// Re-read the service and both independently managed policy receipts. Service
// recreation or a pending route edit invalidates the previous acknowledgement.
func routeNetworkReady(ctx context.Context, c client.Reader, srr *srrv1alpha1.SharedRouteRegistry) bool {
	ref := srr.Spec.Upstream
	name := ref.ServiceNamespace
	if name == "" {
		name = srr.Namespace
	}
	var ns core.Namespace
	var svc core.Service
	var control core.Namespace
	if c.Get(ctx, client.ObjectKey{Name: network.ControlNamespace}, &control) != nil || control.UID == "" || control.DeletionTimestamp != nil {
		return false
	}
	if c.Get(ctx, client.ObjectKey{Name: name}, &ns) != nil || c.Get(ctx, client.ObjectKey{Namespace: name, Name: ref.ServiceName}, &svc) != nil {
		return false
	}
	proof, ok := network.RouteEvidence(srr, &svc)
	if !ok {
		return false
	}
	names := []string{network.UpstreamIngress}
	if isSharedWorkloadNamespace(&ns) && len(svc.Spec.Selector) > 0 {
		names = append(names, network.ProxyIngress)
	}
	for _, kind := range names {
		var p net.NetworkPolicy
		if c.Get(ctx, client.ObjectKey{Namespace: name, Name: kind}, &p) != nil || p.Annotations[network.InstallationKey] != string(control.UID) || !network.ReadyForRoute(&p, &ns, string(srr.UID), proof) {
			return false
		}
	}
	return true
}
