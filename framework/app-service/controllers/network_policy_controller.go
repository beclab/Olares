package controllers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/uniauth"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"

	"github.com/go-logr/logr"
	"github.com/thoas/go-funk"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

const networkPolicyControllerName = "network-policy"

var errTrafficGroupPending = errors.New("traffic-group egress isolation is awaiting readiness")
var errTrafficGroupCutover = errors.New("traffic-group legacy policy cutover")

// NetworkPolicyReconciler owns the namespace baseline and its platform dependencies.
// SecurityReconciler supplies the namespace classification used to build the policies.
type NetworkPolicyReconciler struct {
	client.Client
	ReadinessReader client.Reader
	Logger          *logr.Logger
	DynamicClient   dynamic.Interface
	KubeClient      kubernetes.Interface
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
	// watch the networkpolicy enqueue formarted request
	err = c.Watch(source.Kind(
		mgr.GetCache(),
		&netv1.NetworkPolicy{},
		handler.TypedEnqueueRequestsFromMapFunc(func(_ context.Context, np *netv1.NetworkPolicy) []reconcile.Request {
			return networkPolicyReconcileRequests(np)
		})))

	if err != nil {
		return err
	}
	if err := c.Watch(source.Kind(mgr.GetCache(), &iamv1alpha2.User{},
		handler.TypedEnqueueRequestsFromMapFunc(func(_ context.Context, user *iamv1alpha2.User) []reconcile.Request {
			return tenantAppServiceIngressRequest(user.Name)
		}))); err != nil {
		return err
	}

	if err := watchTrafficGroupNetworkPolicySources(c, mgr.GetCache()); err != nil {
		return err
	}
	if err := c.Watch(source.Kind(mgr.GetCache(), &corev1.ConfigMap{},
		handler.TypedEnqueueRequestsFromMapFunc(func(_ context.Context, cm *corev1.ConfigMap) []reconcile.Request {
			if client.ObjectKeyFromObject(cm) != mesh.EgressReadinessConfig {
				return nil
			}
			requests := make([]reconcile.Request, 0, len(cm.Data))
			for namespace := range cm.Data {
				requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKey{Name: namespace}})
			}
			return requests
		}))); err != nil {
		return err
	}

	return c.Watch(source.Kind(mgr.GetCache(), &corev1.Node{},
		handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, _ *corev1.Node) []reconcile.Request {
			requests, err := r.namespacesShouldAllowNodeTunnel(ctx)
			if err != nil {
				return nil
			}
			return requests
		}), predicate.TypedFuncs[*corev1.Node]{
			UpdateFunc: func(e event.TypedUpdateEvent[*corev1.Node]) bool {
				return isNodeChanged(e.ObjectNew, e.ObjectOld)
			},
			CreateFunc: func(e event.TypedCreateEvent[*corev1.Node]) bool { return isNodeChanged(e.Object) },
			DeleteFunc: func(e event.TypedDeleteEvent[*corev1.Node]) bool { return isNodeChanged(e.Object) },
		}))
}

func (r *NetworkPolicyReconciler) Reconcile(rootCtx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := r.Logger.WithValues("namespace", req.NamespacedName)
	ctx := context.WithValue(rootCtx, loggerKey, logger)
	tenantIngress, err := r.reconcileTenantAppServiceIngress(ctx, req.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	namespace := &corev1.Namespace{}
	if err := r.Get(ctx, req.NamespacedName, namespace); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	// A namespace add can be observed before the classification controller runs.
	// Wait for that controller's namespace update rather than inferring ownership.
	if namespace.DeletionTimestamp.IsZero() &&
		namespace.Labels[security.TrafficGroupLabel] != security.InferTrafficGroup(namespace.Name) {
		return ctrl.Result{}, nil
	}
	reader := r.ReadinessReader
	if reader == nil {
		reader = r.Client
	}
	if namespace.DeletionTimestamp.IsZero() {
		if err := retirePlatformPolicies(ctx, r.Client, reader, namespace.Name); err != nil {
			return ctrl.Result{}, err
		}
	}
	converged, err := mesh.ReconcileHTTPMeshNetworkPolicy(ctx, r.Client, reader, namespace)
	if err != nil {
		return ctrl.Result{}, err
	}
	if converged {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	appServiceScoped, err := mesh.ReconcileAppServiceHTTPIngress(ctx, r.Client, reader, namespace)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileNetworkPolicy(ctx, namespace, appServiceScoped); err != nil {
		if errors.Is(err, errTrafficGroupCutover) {
			// Keep dependency policies up to date even if new observations
			// are needed before the old policies can be retired.
			dependencyErr := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, appServiceScoped)
			if dependencyErr != nil && !errors.Is(dependencyErr, errTrafficGroupPending) {
				err = errors.Join(err, dependencyErr)
			}
		}
		if apierrors.IsConflict(err) {
			logger.Info("Conflict while update namespace network policy.")
			return ctrl.Result{Requeue: true}, nil
		}
		return ctrl.Result{}, err
	}

	if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, appServiceScoped); err != nil {
		if errors.Is(err, errTrafficGroupPending) {
			logger.V(1).Info("Waiting for traffic-group readiness", "reason", err.Error())
			return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
		}
		if apierrors.IsConflict(err) {
			logger.Info("Conflict while update traffic-group network policy.")
			return ctrl.Result{Requeue: true}, nil
		}
		return ctrl.Result{}, err
	}

	if appServiceScoped || tenantIngress {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

// Reconcile an existing isolation policy even during an outage. For first
// activation, dependency egress policies themselves isolate selected Pods, so
// gate those writes as well as the namespace-wide baseline.
func (r *NetworkPolicyReconciler) reconcileTrafficGroupNetworkPolicies(ctx context.Context, ns *corev1.Namespace, appServiceScoped bool) error {
	if !uniauth.TrafficGroupNPDesired() {
		return nil
	}
	if ns == nil || !ns.DeletionTimestamp.IsZero() {
		return nil
	}
	reader := r.ReadinessReader
	if reader == nil {
		reader = r.Client
	}
	baseline := security.NPGroupDefaultDeny(ns.Name)
	var existing netv1.NetworkPolicy
	err := reader.Get(ctx, client.ObjectKeyFromObject(&baseline), &existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil {
		if !security.IsTrafficGroupManagedNP(&existing) {
			return nil
		}
		if r.KubeClient != nil && !meshinagent.IsMeshControlPlaneReady(ctx, r.KubeClient) {
			return r.reconcilePlatformDependencies(ctx, ns.Name, false, usesExplicitNamespaceIngress(ns))
		}
	} else {
		if r.KubeClient == nil || !meshinagent.IsMeshControlPlaneReady(ctx, r.KubeClient) {
			return fmt.Errorf("%w: Linkerd control plane is not ready", errTrafficGroupPending)
		}
		if err := mesh.CheckEgressReadiness(ctx, reader, ns); err != nil {
			return fmt.Errorf("%w: %v", errTrafficGroupPending, err)
		}
	}
	if err := r.reconcilePlatformDependencies(ctx, ns.Name, false, usesExplicitNamespaceIngress(ns)); err != nil {
		return err
	}
	logger := ctx.Value(loggerKey).(logr.Logger)
	for _, np := range security.BuildTrafficGroupIsolationBundle(ns.Name) {
		if np.Name == baseline.Name || (usesExplicitNamespaceIngress(ns) && broadTrafficGroupIngress(np.Name)) {
			continue
		}
		policy := np
		if appServiceScoped {
			mesh.ExcludeAppServiceHTTPPods(&policy)
		}
		if err := r.upsertNetworkPolicy(ctx, &policy); err != nil {
			logger.Error(err, "upsert traffic-group network policy", "name", policy.Name)
			return err
		}
	}
	return r.upsertNetworkPolicy(ctx, &baseline)
}

func (r *NetworkPolicyReconciler) upsertNetworkPolicy(ctx context.Context, desired *netv1.NetworkPolicy) error {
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

func (r *NetworkPolicyReconciler) createOrUpdateNetworkPolicy(ctx context.Context,
	networkPolicy *netv1.NetworkPolicy,
	networkPolicyFix func(np *netv1.NetworkPolicy),
	namespaceNetworkPolicies *security.NetworkPolicies,
) error {
	var nps netv1.NetworkPolicyList
	key := client.ObjectKey{
		Namespace: networkPolicy.Namespace,
		Name:      networkPolicy.Name,
	}
	err := r.List(ctx, &nps, client.InNamespace(networkPolicy.Namespace))
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	if namespaceNetworkPolicies != nil {
		if err := r.pruneNetworkPolicies(ctx, nps.Items, *namespaceNetworkPolicies); err != nil {
			return err
		}
	}
	found := false
	for _, np := range nps.Items {
		if np.Name == key.Name && np.Namespace == key.Namespace {
			previousSpec := np.Spec
			np.Spec = *networkPolicy.Spec.DeepCopy()
			if networkPolicyFix != nil {
				networkPolicyFix(&np)
			}
			if !apiequality.Semantic.DeepEqual(previousSpec, np.Spec) {
				if err := r.Update(ctx, &np); err != nil {
					return err
				}
			}
			found = true
		}
	}

	if apierrors.IsNotFound(err) || !found {
		np := *networkPolicy.DeepCopy()
		if networkPolicyFix != nil {
			networkPolicyFix(&np)
		}

		if err := r.Create(ctx, &np); err != nil {
			return err
		}
	}

	return nil
}

func (r *NetworkPolicyReconciler) pruneNetworkPolicies(ctx context.Context, policies []netv1.NetworkPolicy, desired security.NetworkPolicies) error {
	retainEgress := slices.ContainsFunc(policies, func(np netv1.NetworkPolicy) bool {
		return (np.Name == security.HTTPMeshNetworkPolicyName || np.Name == mesh.AppServiceHTTPPolicyName) &&
			np.Annotations[mesh.HTTPMeshNamespaceUIDAnnotation] != "" &&
			np.Labels[security.RouteControlManagedByLabel] == security.RouteControlManagedByValue
	})
	for _, np := range policies {
		// Separate reconcilers own these policies and their lifecycle.
		if desired.Contains(&np) || isPlatformUpgradePolicy(&np) ||
			np.Annotations["meta.helm.sh/release-name"] != "" || np.Annotations["helm.sh/hook"] != "" ||
			((np.Name == security.HTTPMeshNetworkPolicyName || np.Name == mesh.AppServiceHTTPPolicyName) && np.Annotations[mesh.HTTPMeshNamespaceUIDAnnotation] != "") ||
			(retainEgress && len(np.Spec.Ingress) == 0 && security.NetworkPolicyIsolatesEgress(&np)) ||
			security.IsAppServiceManagedExternalNP(&np) ||
			(uniauth.TrafficGroupNPDesired() && security.IsTrafficGroupManagedNP(&np)) {
			continue
		}
		if security.NamespaceIngressPolicyName(np.Name) != np.Name &&
			(security.NetworkPolicyIsolatesEgress(&np) || len(np.OwnerReferences) != 0 ||
				np.Labels[security.RouteControlManagedByLabel] != "" || np.Annotations["helm.sh/hook"] != "" || np.Annotations["meta.helm.sh/release-name"] != "") {
			continue
		}
		if err := r.Delete(ctx, &np, client.Preconditions{UID: &np.UID, ResourceVersion: &np.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

func (r *NetworkPolicyReconciler) reconcileNetworkPolicy(ctx context.Context, ns *corev1.Namespace, appServiceScoped bool) error {
	logger := ctx.Value(loggerKey).(logr.Logger)
	finalizer := "finalizers.bytetrade.io/namespaces"

	if security.IsPublicNamespace(ns.Name) {
		// public namespace should not have network policy
		return nil
	}

	if ns.ObjectMeta.DeletionTimestamp.IsZero() {
		if !funk.Contains(ns.ObjectMeta.Finalizers, finalizer) {
			ns.ObjectMeta.Finalizers = append(ns.ObjectMeta.Finalizers, finalizer)
			if err := r.Update(ctx, ns); err != nil {
				return err
			}
		}

		var networkPolicy security.NetworkPolicies
		var npFix func(np *netv1.NetworkPolicy)
		if usesExplicitNamespaceIngress(ns) {
			return r.reconcileExplicitNamespaceIngress(ctx, ns)
		}
		if isMiddleware, ok := ns.Labels[security.NamespaceMiddlewareLabel]; ok && isMiddleware == "true" {
			networkPolicy = security.NetworkPolicies{security.NPAllowAll.DeepCopy()}
			networkPolicy.SetName("middleware-np")
			networkPolicy.SetNamespace(ns.Name)
			npFix = func(np *netv1.NetworkPolicy) {
				logger.Info("Update network policy", "name", networkPolicy.Name())
			}
		} else if scope, ok := ns.Labels[constants.AppSharedLabel]; ok && scope == constants.AppSharedTrue {
			// Shared-app namespace.
			//
			// Emits exactly 4 NetworkPolicies into <app>-shared via
			// SharedNamespacePolicies: app-np / shared-np exclude
			// shared-entrance pods so remaining OR policies cannot reopen
			// ClusterIP bypass; system-provider-np and shared-entrance-np
			// keep their own selectors. npFix below still rewrites the
			// owner placeholder on app-np (main only) and drops the owner
			// constraint on the user-space-bfl peer so any user's BFL can
			// dial non-entrance pods.
			//
			// Putting this branch ABOVE the generic ns-owner branch is
			// intentional: V3 namespaces also carry ns-owner (so npFix has
			// an admin to fill in), and without this priority they would
			// otherwise be served by the v1/v2 app-np branch and miss the
			// other three policies.
			networkPolicy = security.SharedNamespacePolicies()
			networkPolicy.SetName("app-np")
			networkPolicy.SetNamespace(ns.Name)
			npFix = func(np *netv1.NetworkPolicy) {
				owner := ns.Labels[security.NamespaceOwnerLabel]
				logger.Info("Update network policy", "name", networkPolicy.Name(), "owner", owner, "scope", scope)
				for i := range np.Spec.Ingress[0].From {
					sel := np.Spec.Ingress[0].From[i].NamespaceSelector
					if sel == nil || sel.MatchLabels == nil {
						continue
					}
					// The user-space-bfl peer would otherwise be pinned to
					// the install-time admin via the NamespaceOwnerLabel
					// placeholder. For v3 we want any user's BFL to reach
					// the shared app, so drop the owner constraint here and
					// keep only ns-type=user-space.
					if t, ok := sel.MatchLabels[security.NamespaceTypeLabel]; ok && t == security.UserSpace {
						delete(sel.MatchLabels, security.NamespaceOwnerLabel)
						continue
					}
					// Other peers that still carry the owner placeholder
					// (user-internal) get rewritten to the admin owner.
					if _, ok := sel.MatchLabels[security.NamespaceOwnerLabel]; ok {
						sel.MatchLabels[security.NamespaceOwnerLabel] = owner
					}
				}
				security.AppendNodeTunnelIngressRule(np, security.NodeTunnelRule())
			}
		} else if owner, ok := ns.Labels[security.NamespaceOwnerLabel]; ok && owner != "" {
			// app namespace networkpolicy
			networkPolicy = security.NetworkPolicies{security.NPAppSpace.DeepCopy()}
			networkPolicy.SetName("app-np")
			networkPolicy.SetNamespace(ns.Name)
			npFix = func(np *netv1.NetworkPolicy) {
				logger.Info("Update network policy", "name", networkPolicy.Name(), "owner", owner)
				for i := range np.Spec.Ingress[0].From {
					if np.Spec.Ingress[0].From[i].NamespaceSelector != nil &&
						np.Spec.Ingress[0].From[i].NamespaceSelector.MatchLabels != nil {

						if _, ok := np.Spec.Ingress[0].From[i].NamespaceSelector.MatchLabels[security.NamespaceOwnerLabel]; ok {
							np.Spec.Ingress[0].From[i].NamespaceSelector.MatchLabels[security.NamespaceOwnerLabel] = owner
						}
					}
				}

				// get app name from np namespace
				depApp, err := r.getAppInNs(np.Namespace, owner)
				if err != nil {
					logger.Info("get app info ", "name", np.Namespace, "err", err, "ignore to add app ref", owner)
				} else if depApp != nil {
					//
					if appRefs, ok := depApp.Spec.Settings["clusterAppRef"]; ok {

						for _, app := range strings.Split(appRefs, ",") {
							if strings.HasSuffix(app, ".*") {
								// it's a app group
								group := strings.TrimSuffix(app, ".*")
								np.Spec.Ingress[0].From = append(np.Spec.Ingress[0].From, netv1.NetworkPolicyPeer{
									NamespaceSelector: &metav1.LabelSelector{
										MatchLabels: map[string]string{
											constants.ApplicationGroupClusterDep: group,
										},
									},
								})

								continue
							}

							np.Spec.Ingress[0].From = append(np.Spec.Ingress[0].From, netv1.NetworkPolicyPeer{
								NamespaceSelector: &metav1.LabelSelector{
									MatchLabels: map[string]string{
										constants.ApplicationClusterDep: app,
									},
								},
							})
						}
					}
				}

				security.AppendNodeTunnelIngressRule(np, security.NodeTunnelRule())
			}
		} else if shared, ok := ns.Labels[security.NamespaceSharedLabel]; ok && shared != "false" {
			// shared namespace networkpolicy
			networkPolicy = security.NetworkPolicies{security.NPSharedSpace.DeepCopy(), security.NPSystemProvider.DeepCopy(), security.NPSharedEntrance.DeepCopy()}
			networkPolicy.SetName("shared-np")
			networkPolicy.SetNamespace(ns.Name)
			npFix = func(np *netv1.NetworkPolicy) {
				logger.Info("Update network policy", "name", networkPolicy.Name())
				// get app name from np namespace
				sharedRefAppName := ns.Labels[constants.ApplicationNameLabel]
				if sharedRefAppName == "" {
					logger.Info("No application name label found in shared namespace, skip adding app ref")
					return
				}

				depAppMgr, err := r.tryToFindDependencyAppMgrOfSharedNamespace(ctx, ns, sharedRefAppName)
				if err != nil {
					logger.Info("get app mgr info ", "name", sharedRefAppName, "err", err, "ignore to add app ref", owner)
				} else if depAppMgr != nil {
					//add app himself to the network policy by default
					np.Spec.Ingress[0].From = append(np.Spec.Ingress[0].From, netv1.NetworkPolicyPeer{
						NamespaceSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								constants.ApplicationClusterDep: sharedRefAppName,
							},
						},
					})

					var appConfig appcfg.ApplicationConfig
					if err := appcfg.GetAppConfig(depAppMgr, &appConfig); err != nil {
						logger.Error(err, "Failed to get app config for shared app", "app", sharedRefAppName)
						return
					}

					for _, app := range appConfig.AppScope.AppRef {
						if app == sharedRefAppName {
							continue
						}

						if strings.HasSuffix(app, ".*") {
							// it's a app group
							group := strings.TrimSuffix(app, ".*")
							np.Spec.Ingress[0].From = append(np.Spec.Ingress[0].From, netv1.NetworkPolicyPeer{
								NamespaceSelector: &metav1.LabelSelector{
									MatchLabels: map[string]string{
										constants.ApplicationGroupClusterDep: group,
									},
								},
							})

							continue
						}

						np.Spec.Ingress[0].From = append(np.Spec.Ingress[0].From, netv1.NetworkPolicyPeer{
							NamespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{
									constants.ApplicationClusterDep: app,
								},
							},
						})
					}
				}

				security.AppendNodeTunnelIngressRule(np, security.NodeTunnelRule())

			} // end of func npFix

		}

		// add the namespace itself to the policy

		if networkPolicy.Main().Spec.Ingress == nil {
			networkPolicy.Main().Spec.Ingress = []netv1.NetworkPolicyIngressRule{}
		}

		if len(networkPolicy.Main().Spec.Ingress) == 0 {
			networkPolicy.Main().Spec.Ingress = append(networkPolicy.Main().Spec.Ingress, netv1.NetworkPolicyIngressRule{
				From: []netv1.NetworkPolicyPeer{},
			})
		}

		if r.namespaceMustAdd(networkPolicy.Main(), ns) && networkPolicy.Name() != "middleware-np" {
			networkPolicy.Main().Spec.Ingress[0].From = append(networkPolicy.Main().Spec.Ingress[0].From, netv1.NetworkPolicyPeer{
				NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{
						"kubernetes.io/metadata.name": ns.Name,
					},
				},
			},
			)
		}

		if appServiceScoped {
			for _, np := range networkPolicy {
				mesh.ExcludeAppServiceHTTPPods(np)
			}
		}

		reader := r.ReadinessReader
		if reader == nil {
			reader = r.Client
		}
		retirement, err := mesh.RetireTrafficGroupLegacyPolicies(ctx, r.Client, reader, ns, networkPolicy, appServiceScoped)
		if err != nil {
			return fmt.Errorf("%w: %w", errTrafficGroupCutover, err)
		}
		protectedPolicies := slices.Clone(retirement.Replacements)
		for i, np := range networkPolicy {
			if security.NamespaceIngressPolicyName(np.Name) != np.Name || retirement.Retired.Has(np.Name) {
				continue
			}
			np.Name = security.NamespaceIngressPolicyName(np.Name)
			protectedPolicies = append(protectedPolicies, np)
			var fix func(np *netv1.NetworkPolicy)
			if i == 0 {
				fix = npFix
			} else if np.Name == security.SharedEntranceNetworkPolicyName {
				fix = func(np *netv1.NetworkPolicy) {
					security.AppendNodeTunnelIngressRule(np, security.NodeTunnelRule())
				}
			}
			if fix != nil {
				fix(np)
			}
			if len(np.Spec.PolicyTypes) == 0 {
				np.Spec.PolicyTypes = []netv1.PolicyType{netv1.PolicyTypeIngress}
			}
			if err := r.createOrUpdateNetworkPolicy(ctx, np, nil, nil); err != nil {
				return err
			}
		}
		// Finish every replacement write before deleting the previous generation.
		var live netv1.NetworkPolicyList
		if err := reader.List(ctx, &live, client.InNamespace(ns.Name)); err != nil {
			return err
		}
		for _, desired := range protectedPolicies {
			found := slices.ContainsFunc(live.Items, func(policy netv1.NetworkPolicy) bool {
				return policy.Name == desired.Name && policy.DeletionTimestamp.IsZero() &&
					apiequality.Semantic.DeepEqual(policy.Spec, desired.Spec)
			})
			if !found {
				return fmt.Errorf("namespace policy %s/%s is not current", ns.Name, desired.Name)
			}
		}
		return r.pruneNetworkPolicies(ctx, live.Items, protectedPolicies)

	} else if slices.Contains(ns.Finalizers, finalizer) {
		// Kubernetes deletes namespaced resources. Removing this controller's
		// finalizer must not depend on deleting another writer's policies.
		ns.ObjectMeta.Finalizers = funk.FilterString(ns.ObjectMeta.Finalizers,
			func(item string) bool {
				return item != finalizer
			},
		)
		if err := r.Update(ctx, ns); err != nil {
			return err
		}
	}
	return nil
}

func (r *NetworkPolicyReconciler) namespaceMustAdd(networkPolicy *netv1.NetworkPolicy, ns *corev1.Namespace) bool {
	for _, i := range networkPolicy.Spec.Ingress {
		for _, f := range i.From {
			if f.NamespaceSelector != nil && f.NamespaceSelector.MatchLabels != nil {
				if v, ok := f.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; ok && v == ns.Name {
					return false
				}
			}
		}
	}

	return true
}

func (r *NetworkPolicyReconciler) namespacesShouldAllowNodeTunnel(ctx context.Context) ([]reconcile.Request, error) {
	schemeGroupVersionResource := schema.GroupVersionResource{Group: "iam.kubesphere.io", Version: "v1alpha2", Resource: "users"}
	users, err := r.DynamicClient.Resource(schemeGroupVersionResource).List(ctx, metav1.ListOptions{})
	if err != nil {
		r.Logger.Error(err, "Failed to list user")
		return nil, err
	}

	var reqs []reconcile.Request

	for _, n := range []string{
		"os-network",
		"os-platform",
		"os-framework",
		"os-gateway",
		"kube-system",
		"kubesphere-monitoring-system",
		"kubesphere-system",
	} {
		reqs = append(reqs, reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name: n,
			},
		})
	}

	for _, u := range users.Items {
		reqs = append(reqs, reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name: "user-space-" + u.GetName(),
			},
		})
		reqs = append(reqs, reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name: "user-system-" + u.GetName(),
			},
		})
	}

	return reqs, nil
}

func isNodeChanged(obj ...metav1.Object) bool {
	o := obj[0]
	// network policy should be reconciled when nodes are changed
	if _, ok := o.(*corev1.Node); ok {
		if len(obj) > 1 {
			o1 := obj[0].(*corev1.Node)
			o2 := obj[1].(*corev1.Node)

			return o1.Annotations[utils.CalicoTunnelAddrAnnotation] != o2.Annotations[utils.CalicoTunnelAddrAnnotation]
		}
		return true
	}

	return false
}
func (r *NetworkPolicyReconciler) tryToFindDependencyAppMgrOfSharedNamespace(ctx context.Context, ns *corev1.Namespace, sharedRefAppName string) (*v1alpha1.ApplicationManager, error) {
	// try to find the dependency app in the namespace
	owner := ns.Labels[constants.ApplicationInstallUserLabel]

	namespace := fmt.Sprintf("%s-%s", sharedRefAppName, owner)
	depApp, err := r.getAppMgrInNs(namespace, owner)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			klog.Info("dependency app not found in install user's app , try to find in other admin user, ", sharedRefAppName)
			var appMgrs v1alpha1.ApplicationManagerList
			if err := r.List(ctx, &appMgrs); err == nil {
				for _, appMgr := range appMgrs.Items {
					if appMgr.Spec.AppName == sharedRefAppName && appMgr.Spec.AppOwner != owner {
						return depApp, nil
					}
				} // end of loop appMgrs.Items
			} else {
				klog.Error(err, "Failed to list application managers")
				return nil, err
			}

		} // end of if !apierrors.IsNotFound(err)

		klog.Error("failed to get dependency app manager in namespace, ", namespace, " err: ", err)
	} // end of if err != nil

	return depApp, nil
}

func (r *NetworkPolicyReconciler) getAppInNs(ns, owner string) (*v1alpha1.Application, error) {
	appName := getAppNameFromNPName(ns, owner)

	if len(appName) > 0 {
		appName = fmt.Sprintf("%s-%s", ns, appName)
		key := types.NamespacedName{Name: appName}
		var depApp v1alpha1.Application
		err := r.Get(context.Background(), key, &depApp)
		if err != nil {
			r.Logger.Info("Get app info ", "name", appName, "err", err)
			return nil, err
		}

		return &depApp, nil
	}

	return nil, nil
}

func (r *NetworkPolicyReconciler) getAppMgrInNs(ns, owner string) (*v1alpha1.ApplicationManager, error) {
	appName := getAppNameFromNPName(ns, owner)

	if len(appName) > 0 {
		appName = fmt.Sprintf("%s-%s", ns, appName)
		key := types.NamespacedName{Name: appName}
		var depAppMgr v1alpha1.ApplicationManager
		err := r.Get(context.Background(), key, &depAppMgr)
		if err != nil {
			r.Logger.Info("Get app manager ", "name", appName, "err", err)
			return nil, err
		}

		return &depAppMgr, nil
	}
	return nil, nil
}
