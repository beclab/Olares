package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/beclab/Olares/framework/app-service/pkg/cluster"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
)

// SharedRouteProducerReconciler turns shared gateway-mode Applications into
// SharedRouteRegistry objects (one per sharedEntrance). It is the SRR producer;
// the separate SRR controller turns SRRs into HTTPRoutes.
type SharedRouteProducerReconciler struct {
	Client client.Client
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
	return reconcile.Result{}, r.reconcileApp(ctx, app)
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
		klog.Warningf("ensure gateway route-mode for app %s err=%v", app.Spec.Name, err)
	}
	if !IsOptedIn(app) {
		return DeleteAllForApp(ctx, r.Client, app)
	}

	var sharedViewers []iamv1alpha2.User
	if hasSharedBrowserEntrances(app) {
		var users iamv1alpha2.UserList
		if err := r.Client.List(ctx, &users); err != nil {
			return err
		}
		sharedViewers = users.Items
	}
	if err := r.revokeStaleSharedViewerRoutes(ctx, app, sharedViewers); err != nil {
		return err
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

	zone := ""
	if len(app.Spec.Entrances) != 0 && app.Spec.Owner != "" {
		var err error
		zone, err = registeredApplicationZone(ctx, r.Client, app.Spec.Owner)
		if err != nil {
			return err
		}
	}

	for i := range app.Spec.Entrances {
		if zone == "" {
			break
		}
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
		spec.HostPatterns, err = bindApplicationAuthorities(app.EffectiveSettings(app.Spec.Owner), entrance.Name, zone, spec.HostPatterns)
		if err != nil {
			return fmt.Errorf("bind authorities for entrance %q: %w", entrance.Name, err)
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

	if hasSharedBrowserEntrances(app) {
		return r.reconcileSharedViewers(ctx, app, sharedViewers, platformDomain, desired)
	}
	if err := PruneEntranceSRRs(ctx, r.Client, app, desired); err != nil {
		return fmt.Errorf("prune stale SRRs: %w", err)
	}
	return nil
}

func registeredApplicationZone(ctx context.Context, c client.Client, user string) (string, error) {
	var config corev1.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: "user-space-" + user, Name: "zone-ssl-config"}, &config); err != nil {
		return "", client.IgnoreNotFound(err)
	}
	if !config.DeletionTimestamp.IsZero() {
		return "", nil
	}
	zone := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(config.Data["zone"]), "."))
	if normalized, err := NormalizeHostOrLogicalPattern(zone); err != nil || normalized != zone || strings.Contains(zone, "*") {
		return "", nil
	}
	return zone, nil
}

func hasSharedBrowserEntrances(app *appv1alpha1.Application) bool {
	// Shared Applications are visible to every tenant, as in the app list API.
	return appv1alpha1.IsShared(app) && len(app.Spec.Entrances) > 0
}

func sharedViewerEligible(user *iamv1alpha2.User) bool {
	return user.DeletionTimestamp.IsZero() && activeusers.IsActivated(user)
}

// Revoke viewer routes when sharing, the entrance, or the viewer's activation
// is removed, even if the owner's route cannot be updated.
func (r *SharedRouteProducerReconciler) revokeStaleSharedViewerRoutes(ctx context.Context, app *appv1alpha1.Application,
	users []iamv1alpha2.User) error {
	eligible := make(map[string]bool, len(users))
	for i := range users {
		if sharedViewerEligible(&users[i]) && users[i].Name != app.Spec.Owner {
			eligible[users[i].Name] = true
		}
	}
	entrances := make(map[string]bool, len(app.Spec.Entrances))
	for _, entrance := range app.Spec.Entrances {
		entrances[entrance.Name] = entrance.Name != "" && entrance.Host != "" && entrance.Port > 0
	}
	var routes srrv1alpha1.SharedRouteRegistryList
	if err := r.Client.List(ctx, &routes, client.InNamespace(app.Spec.Namespace),
		client.MatchingLabels{"app.kubernetes.io/instance": app.Spec.Name}); err != nil {
		return err
	}
	var deleteErr error
	for i := range routes.Items {
		route := &routes.Items[i]
		viewer := route.Annotations[AnnotationBrowserViewer]
		if viewer == "" || !metav1.IsControlledBy(route, app) ||
			(eligible[viewer] && entrances[route.Labels["gateway.olares.io/entrance"]]) {
			continue
		}
		uid := route.UID
		deleteErr = errors.Join(deleteErr, client.IgnoreNotFound(r.Client.Delete(ctx, route, client.Preconditions{UID: &uid})))
	}
	return deleteErr
}

func (r *SharedRouteProducerReconciler) reconcileSharedViewers(ctx context.Context, app *appv1alpha1.Application,
	users []iamv1alpha2.User, platformDomain string, desired map[string]struct{}) error {
	var reconcileErr error
	for i := range users {
		user := &users[i]
		if user.Name == app.Spec.Owner || !sharedViewerEligible(user) {
			continue
		}
		names, err := r.reconcileSharedViewer(ctx, app, user.Name, platformDomain)
		for _, name := range names {
			desired[name] = struct{}{}
		}
		reconcileErr = errors.Join(reconcileErr, err)
	}
	// Revoke non-eligible viewers even if a different viewer failed to reconcile.
	return errors.Join(reconcileErr, PruneEntranceSRRs(ctx, r.Client, app, desired))
}

func (r *SharedRouteProducerReconciler) reconcileSharedViewer(ctx context.Context, app *appv1alpha1.Application,
	user, platformDomain string) ([]string, error) {
	zone, zoneErr := registeredApplicationZone(ctx, r.Client, user)
	if zone == "" && zoneErr == nil {
		return nil, nil
	}
	view := app.DeepCopy()
	isRouter := app.Spec.Name == "router" && app.Spec.Namespace == "router-shared"
	view.Spec.Entrances = app.EffectiveEntrances(user)
	view.Spec.Settings = app.EffectiveSettings(user)
	hash := sha256.Sum256([]byte(user))
	localZone := strings.SplitN(zone, ".", 2)[0] + ".olares.local"
	var names []string
	var reconcileErr error
	for i, declared := range app.Spec.Entrances {
		entrance := view.Spec.Entrances[i]
		// Per-user overlays can rename browser authorities, but they must not
		// publish a new upstream or change the declared Service port.
		if declared.Name == "" || declared.Host == "" || declared.Port <= 0 ||
			entrance.Name != declared.Name || entrance.Host != declared.Host || entrance.Port != declared.Port {
			continue
		}
		if isRouter && (entrance.Name != "router-frontend" || entrance.Host != "router-svc" || entrance.Port != 80) {
			continue
		}
		name := fmt.Sprintf("%s-v-%x", ResourceNameForEntranceApp(app.Spec.Appid, entrance.Name), hash[:8])
		if zoneErr != nil {
			names = append(names, name)
			continue
		}
		svc, err := resolveApplicationEntranceService(ctx, r.Client, app, entrance.Host)
		if err != nil {
			names = append(names, name)
			reconcileErr = errors.Join(reconcileErr, err)
			continue
		}
		if !slices.ContainsFunc(svc.Spec.Ports, func(port corev1.ServicePort) bool {
			return port.Port == entrance.Port && (port.Protocol == "" || port.Protocol == corev1.ProtocolTCP)
		}) {
			reconcileErr = errors.Join(reconcileErr, fmt.Errorf("viewer entrance %q has no declared TCP port on Service %s/%s", entrance.Name, svc.Namespace, svc.Name))
			continue
		}
		// Retain an existing viewer route on transient reconciliation errors.
		names = append(names, name)
		spec, err := BuildSpecForEntrance(view, entrance, i, len(view.Spec.Entrances), svc, platformDomain, srrv1alpha1.EntranceClassApplication)
		if err == nil {
			spec.HostPatterns, err = bindApplicationAuthorities(view.Spec.Settings, entrance.Name, zone, spec.HostPatterns)
		}
		if err != nil {
			reconcileErr = errors.Join(reconcileErr, err)
			continue
		}
		if !isRouter {
			// A viewer route only claims names in that viewer's registered zones.
			spec.HostPatterns = slices.DeleteFunc(spec.HostPatterns, func(host string) bool {
				return !strings.HasSuffix(host, "."+zone) && !strings.HasSuffix(host, "."+localZone)
			})
		}
		for _, host := range spec.HostPatterns {
			if err = CheckLogicalPatternUniqueness(ctx, r.Client, host, app.Spec.Namespace, name); err != nil {
				break
			}
		}
		if err != nil {
			reconcileErr = errors.Join(reconcileErr, err)
			continue
		}
		_, err = reconcileEntrance(ctx, r.Client, app, entrance.Name, name, spec, map[string]string{
			AnnotationExtAuthUser: user, AnnotationAuthMode: AuthModeExtAuth, AnnotationBrowserViewer: user,
		})
		reconcileErr = errors.Join(reconcileErr, err)
	}
	return names, errors.Join(zoneErr, reconcileErr)
}

// bindApplicationAuthorities materializes the tenant's registered zone and
// per-entrance custom domains. A zone label never derives the tenant identity.
func bindApplicationAuthorities(settings map[string]string, entrance, zone string, logical []string) ([]string, error) {
	var custom map[string]map[string]string
	if raw := settings["customDomain"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &custom); err != nil {
			return nil, err
		}
	}
	primary := strings.SplitN(zone, ".", 2)[0]
	localZone := primary + ".olares.local"
	seen := make(map[string]bool)
	var hosts []string
	add := func(raw string) error {
		host, err := NormalizeHostOrLogicalPattern(raw)
		if err != nil {
			return err
		}
		if strings.Contains(host, "*") {
			return fmt.Errorf("application entrance requires an exact authority")
		}
		if !seen[host] {
			hosts = append(hosts, host)
			seen[host] = true
		}
		return nil
	}
	addPrefix := func(prefix string) error {
		if err := add(prefix + "." + zone); err != nil {
			return err
		}
		return add(prefix + "." + localZone)
	}
	for _, pattern := range logical {
		label, _, _ := strings.Cut(pattern, ".*.")
		if err := addPrefix(label); err != nil {
			return nil, err
		}
	}
	if prefix := custom[entrance]["third_level_domain"]; prefix != "" {
		if err := addPrefix(prefix); err != nil {
			return nil, err
		}
	}
	if host := custom[entrance]["third_party_domain"]; host != "" {
		if err := add(host); err != nil {
			return nil, err
		}
	}
	return hosts, nil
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
	const ownerIndex = "gateway.olares.io/application-owner"
	const sharedViewerIndex = "gateway.olares.io/shared-browser-entrances"
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &appv1alpha1.Application{}, sharedViewerIndex, func(obj client.Object) []string {
		if hasSharedBrowserEntrances(obj.(*appv1alpha1.Application)) {
			return []string{"true"}
		}
		return nil
	}); err != nil {
		return err
	}
	sharedViewerRequests := func(ctx context.Context) []reconcile.Request {
		return r.requestsForApplications(ctx, client.MatchingFields{sharedViewerIndex: "true"})
	}
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &appv1alpha1.Application{}, ownerIndex, func(obj client.Object) []string {
		return []string{obj.(*appv1alpha1.Application).Spec.Owner}
	}); err != nil {
		return err
	}
	return ctrl.NewControllerManagedBy(mgr).
		Named("shared-route-producer").
		For(&appv1alpha1.Application{}).
		Watches(&iamv1alpha2.User{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
			return sharedViewerRequests(ctx)
		}), builder.WithPredicates(predicate.Funcs{
			UpdateFunc: func(event event.UpdateEvent) bool {
				return sharedViewerEligible(event.ObjectOld.(*iamv1alpha2.User)) != sharedViewerEligible(event.ObjectNew.(*iamv1alpha2.User))
			},
		})).
		Watches(&corev1.ConfigMap{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
			return append(r.requestsForApplications(ctx, client.MatchingFields{
				ownerIndex: strings.TrimPrefix(obj.GetNamespace(), "user-space-"),
			}), sharedViewerRequests(ctx)...)
		}), builder.WithPredicates(predicate.NewPredicateFuncs(func(obj client.Object) bool {
			return obj.GetName() == "zone-ssl-config" && strings.HasPrefix(obj.GetNamespace(), "user-space-")
		}))).
		Complete(r)
}

func (r *SharedRouteProducerReconciler) requestsForApplications(ctx context.Context, options client.ListOption) []reconcile.Request {
	var apps appv1alpha1.ApplicationList
	if err := r.Client.List(ctx, &apps, options); err != nil {
		klog.Warningf("list applications affected by tenant host change: %v", err)
		return nil
	}
	requests := make([]reconcile.Request, 0, len(apps.Items))
	for i := range apps.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&apps.Items[i])})
	}
	return requests
}
