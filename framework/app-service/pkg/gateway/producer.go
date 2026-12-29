package gateway

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/cluster"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// SharedRouteProducerReconciler turns shared gateway-mode Applications into
// SharedRouteRegistry objects (one per sharedEntrance). It is the SRR producer;
// the separate SRR controller turns SRRs into HTTPRoutes.
type SharedRouteProducerReconciler struct {
	Client       client.Client
	viewerReader client.Reader
}

// Reconcile writes the per-entrance SRRs for one Application, or removes them
// when the app is not a gateway shared app / has opted out / is gone.
func (r *SharedRouteProducerReconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if r == nil || r.Client == nil {
		return reconcile.Result{}, nil
	}
	app := &appv1alpha1.Application{}
	if err := r.Client.Get(ctx, req.NamespacedName, app); err != nil {
		// Application gone: owner-ref GC removes the SRRs, nothing to do.
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	result := reconcile.Result{}
	if entryApplication(app) {
		result.RequeueAfter = time.Minute
	}
	return result, r.reconcileApp(ctx, app)
}

func (r *SharedRouteProducerReconciler) reconcileApp(ctx context.Context, app *appv1alpha1.Application) error {
	if app == nil || app.Spec.Namespace == "" || app.Spec.Name == "" {
		return nil
	}
	// Convergence path for the route-mode automation: shared apps created
	// before app-gateway was ready, or whose annotation was removed, get the
	// gateway annotation on the next Application event. The patch triggers
	// another reconcile that then passes the opt-in check below.
	if err := EnsureRouteModeAnnotation(ctx, r.Client, app); err != nil {
		return fmt.Errorf("ensure gateway route-mode for app %s: %w", app.Spec.Name, err)
	}
	if !IsOptedIn(app) && !entryApplication(app) {
		return DeleteAllForApp(ctx, r.Client, app)
	}

	// Remove the legacy "shared-<appName>" SRR, then write one per entrance.
	if err := Delete(ctx, r.Client, app); err != nil {
		return fmt.Errorf("remove legacy SRR: %w", err)
	}

	platformDomain := cluster.GetPlatformDomain(ctx)
	if platformDomain == "" {
		return fmt.Errorf("platformDomain is empty")
	}
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	if appid == "" {
		return fmt.Errorf("invalid appid in app.spec.appid for app %q", app.Spec.Name)
	}
	desired := make(map[string]struct{}, len(app.Spec.SharedEntrances)+len(app.Spec.Entrances))

	for i := range app.Spec.SharedEntrances {
		entrance := app.Spec.SharedEntrances[i]
		if entrance.Name == "" {
			klog.Warningf("SRR skip: app=%s entrance#%d has empty name", app.Spec.Name, i)
			continue
		}
		if entrance.Host == "" {
			return fmt.Errorf("shared entrance %q on app %s has empty host", entrance.Name, app.Spec.Name)
		}
		svc, err := ResolveSharedEntranceService(ctx, r.Client, app, entrance.Host)
		if err != nil {
			return fmt.Errorf("resolve backing service for entrance %q: %w", entrance.Name, err)
		}
		spec, err := BuildSpecForEntrance(app, entrance, i, len(app.Spec.SharedEntrances), svc, platformDomain,
			srrv1alpha1.EntranceClassShared)
		if err != nil {
			return fmt.Errorf("build SRR spec for entrance %q: %w", entrance.Name, err)
		}
		name := ResourceNameForEntrance(appid, entrance.Name)
		for _, hp := range spec.HostPatterns {
			if err := CheckLogicalPatternUniqueness(ctx, r.Client, hp, app.Spec.Namespace, name); err != nil {
				return fmt.Errorf("uniqueness check for entrance %q pattern %q: %w", entrance.Name, hp, err)
			}
		}
		if _, err := ReconcileForEntrance(ctx, r.Client, app, entrance, spec); err != nil {
			return err
		}
		desired[name] = struct{}{}
		klog.V(1).Infof("SRR reconciled app=%s/%s entrance=%s name=%s hostPatterns=%v upstream=%s/%s:%d",
			app.Spec.Namespace, app.Spec.Name, entrance.Name, name, spec.HostPatterns,
			spec.Upstream.ServiceNamespace, spec.Upstream.ServiceName, spec.Upstream.Port)
	}

	var viewers []ViewerTenant
	var zone string
	if entryApplication(app) && len(app.Spec.Entrances) > 0 {
		var owner iam.User
		if err := r.Client.Get(ctx, client.ObjectKey{Name: app.Spec.Owner}, &owner); err != nil {
			return err
		}
		zone = owner.Annotations["bytetrade.io/zone"]
		if zone == "" || owner.UID == "" || owner.DeletionTimestamp != nil {
			return fmt.Errorf("missing tenant zone")
		}
	}
	for i := range app.Spec.Entrances {
		entrance := app.Spec.Entrances[i]
		if entrance.Name == "" {
			klog.Warningf("SRR skip: app=%s entrance#%d has empty name", app.Spec.Name, i)
			continue
		}
		if entrance.Host == "" {
			klog.Warningf("SRR skip: app=%s entrance#%d has empty host", app.Spec.Name, i)
			continue
		}
		svc, err := resolveApplicationEntranceService(ctx, r.Client, app, entrance.Host)
		if err != nil {
			return fmt.Errorf("resolve backing service for application entrance %q: %w", entrance.Name, err)
		}
		spec, err := BuildSpecForEntrance(app, entrance, i, len(app.Spec.Entrances), svc, platformDomain,
			srrv1alpha1.EntranceClassApplication)
		if err != nil {
			return fmt.Errorf("build SRR spec for application entrance %q: %w", entrance.Name, err)
		}
		if zone != "" {
			if appcfg.IsShared(app) {
				if viewers == nil {
					var listErr error
					viewers, listErr = ListViewerTenants(ctx, r.viewerReader)
					if listErr != nil {
						klog.Errorf("gateway: list viewers failed: %v", listErr)
						return listErr
					}
				}
				hosts, _, authErr := SharedViewerAuthorities(app, i, viewers)
				if authErr != nil {
					klog.Errorf("gateway: shared viewer authorities app=%s entrance=%s: %v", app.Spec.Name, entrance.Name, authErr)
					return authErr
				}
				spec.HostPatterns = hosts
				klog.V(1).Infof("gateway: shared viewer authorities app=%s entrance=%s viewers=%d hosts=%d",
					app.Spec.Name, entrance.Name, len(viewers), len(hosts))
			} else {
				spec.HostPatterns, err = ApplicationAuthorities(app, i, zone)
				if err != nil {
					return err
				}
			}
		}
		name := ResourceNameForEntranceApp(appid, entrance.Name)
		for _, hp := range spec.HostPatterns {
			if err := CheckLogicalPatternUniqueness(ctx, r.Client, hp, app.Spec.Namespace, name); err != nil {
				return fmt.Errorf("uniqueness check for application entrance %q pattern %q: %w", entrance.Name, hp, err)
			}
		}
		if _, err := ReconcileForEntrance(ctx, r.Client, app, entrance, spec); err != nil {
			return err
		}
		desired[name] = struct{}{}
		klog.V(1).Infof("application SRR reconciled app=%s/%s entrance=%s name=%s hostPatterns=%v upstream=%s/%s:%d",
			app.Spec.Namespace, app.Spec.Name, entrance.Name, name, spec.HostPatterns,
			spec.Upstream.ServiceNamespace, spec.Upstream.ServiceName, spec.Upstream.Port)
	}

	if err := PruneEntranceSRRs(ctx, r.Client, app, desired); err != nil {
		return fmt.Errorf("prune stale SRRs: %w", err)
	}
	return nil
}

func resolveApplicationEntranceService(ctx context.Context, c client.Client,
	app *appv1alpha1.Application, serviceName string) (*corev1.Service, error) {
	if app == nil || app.Spec.Namespace == "" {
		return nil, fmt.Errorf("application or spec.namespace is empty")
	}
	if serviceName == "" {
		return nil, fmt.Errorf("application entrance service name is empty")
	}
	svc := &corev1.Service{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: app.Spec.Namespace, Name: serviceName}, svc); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("backing service %q not found in %s", serviceName, app.Spec.Namespace)
		}
		return nil, fmt.Errorf("get backing service %s/%s: %w", app.Spec.Namespace, serviceName, err)
	}
	return svc, nil
}

// SetupWithManager registers the producer against Applications.
func (r *SharedRouteProducerReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r == nil {
		return nil
	}
	if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	r.viewerReader = mgr.GetAPIReader()
	return ctrl.NewControllerManagedBy(mgr).
		Named("shared-route-producer").
		For(&appv1alpha1.Application{}).
		Watches(&iam.User{}, handler.EnqueueRequestsFromMapFunc(r.enqueueSharedApps)).
		Complete(r)
}

func (r *SharedRouteProducerReconciler) enqueueSharedApps(ctx context.Context, _ client.Object) []reconcile.Request {
	if r == nil || r.Client == nil {
		return nil
	}
	var apps appv1alpha1.ApplicationList
	if err := r.Client.List(ctx, &apps); err != nil {
		klog.Errorf("gateway: list viewers failed: %v", err)
		return nil
	}
	out := make([]reconcile.Request, 0, len(apps.Items))
	for i := range apps.Items {
		app := &apps.Items[i]
		if entryApplication(app) && appcfg.IsShared(app) {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(app)})
		}
	}
	return out
}

func entryApplication(app *appv1alpha1.Application) bool {
	return os.Getenv("TRAFFIC_ENTRY_UID") != "" && !app.Spec.IsSysApp && app.Spec.Owner != "" && !strings.HasPrefix(app.Spec.Namespace, "user-") && !strings.HasPrefix(app.Spec.Namespace, "os-")
}
