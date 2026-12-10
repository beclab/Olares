package controllers

import (
	"context"
	"errors"
	"fmt"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

const networkPolicyControllerName = catalog.Owner

var errTrafficGroupCutover = errors.New("traffic-group legacy policy cutover")

// NetworkPolicyReconciler owns the namespace baseline and its platform dependencies.
// SecurityReconciler supplies the namespace classification used to build the policies.
type NetworkPolicyReconciler struct {
	client.Client
	RetireTenantProxy bool
	ReadinessReader   client.Reader
	Logger            *logr.Logger
	DynamicClient     dynamic.Interface
	KubeClient        kubernetes.Interface
}

func (r *NetworkPolicyReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Client = mgr.GetClient()
	r.ReadinessReader = mgr.GetAPIReader()
	logger := ctrl.Log.WithName("controllers").WithName(networkPolicyControllerName)
	r.Logger = &logger
	c, err := ctrl.NewControllerManagedBy(mgr).
		Named(networkPolicyControllerName).
		For(&corev1.Namespace{}).
		Build(r)
	if err != nil {
		return err
	}
	// A policy change enqueues its target and any affected source namespace.
	err = c.Watch(source.Kind(
		mgr.GetCache(),
		&netv1.NetworkPolicy{},
		handler.TypedEnqueueRequestsFromMapFunc(func(_ context.Context, np *netv1.NetworkPolicy) []reconcile.Request {
			return networkPolicyReconcileRequests(np)
		})))

	if err != nil {
		return err
	}

	if err := watchTrafficGroupNetworkPolicySources(c, mgr.GetCache()); err != nil {
		return err
	}

	return nil
}

func (r *NetworkPolicyReconciler) Reconcile(rootCtx context.Context, req ctrl.Request) (ctrl.Result, error) {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	logger := r.Logger.WithValues("namespace", req.NamespacedName)
	ctx := context.WithValue(rootCtx, loggerKey, logger)
	var ns corev1.Namespace
	if err := r.Get(ctx, req.NamespacedName, &ns); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !ns.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	if err := r.reconcileExplicitNamespaceIngress(ctx, &ns); err != nil {
		return ctrl.Result{}, err
	}
	reader := r.ReadinessReader
	if reader == nil {
		reader = r.Client
	}
	if r.DynamicClient != nil && (ns.Name == appServiceNamespace || ns.Name == "os-platform") {
		if err := r.reconcileReleaseMesh(ctx, reader, ns.Name); err != nil {
			return ctrl.Result{}, err
		}
	}
	if ns.Name == appServiceNamespace && r.DynamicClient != nil {
		if err := r.reconcileAuthEnrollment(ctx, reader); err != nil {
			return ctrl.Result{}, err
		}
	}
	if err := r.pruneLegacyIngress(ctx, reader, &ns); err != nil {
		return ctrl.Result{}, err
	}
	if err := retirePlatformPolicies(ctx, r.Client, reader, ns.Name); err != nil {
		return ctrl.Result{}, err
	}
	if _, err := r.reconcileTenantAppServiceIngress(ctx, ns.Name); err != nil && !meta.IsNoMatchError(err) {
		return ctrl.Result{}, err
	}
	// Optional Linkerd APIs can appear after the controller starts.
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *NetworkPolicyReconciler) upsertNetworkPolicy(ctx context.Context, desired *netv1.NetworkPolicy) error {
	if r.RetireTenantProxy {
		catalog.WithdrawTenantProxy(desired)
	}
	var existing netv1.NetworkPolicy
	err := r.Get(ctx, types.NamespacedName{Namespace: desired.Namespace, Name: desired.Name}, &existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if !security.IsTrafficGroupManagedNP(&existing) {
		return fmt.Errorf("refusing to change NetworkPolicy %s/%s owned by another writer", existing.Namespace, existing.Name)
	}
	if apiequality.Semantic.DeepEqual(existing.Spec, desired.Spec) {
		labelsMatch := true
		for k, v := range desired.Labels {
			if existing.Labels[k] != v {
				labelsMatch = false
				break
			}
		}
		if labelsMatch {
			return nil
		}
	}
	existing.Spec = *desired.Spec.DeepCopy()
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	for k, v := range desired.Labels {
		existing.Labels[k] = v
	}
	return r.Update(ctx, &existing)
}
