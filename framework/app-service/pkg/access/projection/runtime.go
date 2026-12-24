package projection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"sync/atomic"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apps "k8s.io/api/apps/v1"
	authentication "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

type runtimeController struct {
	registry  access.Registry
	uid       types.UID
	executor  types.UID
	spaces    map[string]types.UID
	daemons   map[string]bool
	restart   context.CancelFunc
	index     atomic.Pointer[dependencyIndex]
	dispatch  chan event.GenericEvent
	nextAudit time.Time
}

// Relinquished lets legacy reconcilers keep their other responsibilities.
// Admission fences the actual writes, including races with a stale reader.
// An installation pin must remain present until all handoffs are undone.
func Relinquished(ctx context.Context, r client.Reader, namespace string) (bool, error) {
	pin, enabled := os.LookupEnv("TRAFFIC_INSTALLATION_UID")
	if !enabled {
		return false, nil
	}
	var control core.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control); err != nil {
		return false, err
	}
	spaces, _, err := access.Scope(&control, types.UID(pin))
	if err != nil || spaces[namespace].UID == "" {
		return false, err
	}
	var ns core.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: namespace}, &ns); err != nil {
		return false, err
	}
	if ns.UID != spaces[namespace].UID {
		return false, fmt.Errorf("namespace identity changed during handoff")
	}
	return true, nil
}

func (c *runtimeController) authority(ctx context.Context) (access.Authority, error) {
	a, err := c.registry.Guarded(ctx, c.uid)
	if err != nil && !(err == access.ErrGuardDrift && a.WithdrawOnly()) {
		return access.Authority{}, err
	}
	if c.executor == "" || a.Writers[access.Executor] != c.executor {
		return access.Authority{}, fmt.Errorf("executor identity changed")
	}
	if len(a.Fences) == 0 {
		return access.Authority{}, fmt.Errorf("missing executor namespace")
	}
	spaces := map[string]types.UID{}
	for name, f := range a.Fences {
		spaces[name] = f.UID
	}
	if c.spaces == nil {
		c.spaces = spaces
		c.daemons = a.DaemonNamespaces()
	} else if !maps.Equal(c.spaces, spaces) || !maps.Equal(c.daemons, a.DaemonNamespaces()) {
		if c.restart != nil {
			c.restart()
		}
		return access.Authority{}, fmt.Errorf("installation scope changed; restart required")
	}
	return a, nil
}

// Admission retains fences until the final DELETE, even after Kubernetes
// removed namespaced RBAC. Don't start informers or resolve callers there.
// Filter on startup and index refresh, never per route or per Pod.
func (c *runtimeController) liveFences(ctx context.Context, fences map[string]access.Fence) (map[string]access.Fence, error) {
	// The Mesh role may get enrolled names only.
	spaces := c.registry.Client.CoreV1().Namespaces()
	live := make(map[string]access.Fence, len(fences))
	for name, f := range fences {
		ns, err := spaces.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if f.UID != "" && ns.UID == f.UID && ns.DeletionTimestamp == nil && ns.Status.Phase == core.NamespaceActive {
			live[name] = f
		}
	}
	// Empty namespace sets mean cluster-wide watches in controller-runtime.
	if len(live) == 0 {
		return nil, fmt.Errorf("no live executor namespaces")
	}
	return live, nil
}

func (i Installation) recheck(now time.Time) time.Duration {
	delay := 5 * time.Minute
	consider := func(t time.Time) {
		if t.After(now) {
			delay = min(delay, t.Sub(now))
		}
	}
	consider(i.EvidenceUntil)
	for _, g := range i.Registrations {
		if g.Request != nil {
			value, _, _ := unstructured.NestedString(g.Request.Object, "spec", "expiresAt")
			expiry, _ := time.Parse(time.RFC3339, value)
			consider(expiry)
		}
	}
	return delay
}

func (c *runtimeController) Reconcile(ctx context.Context, key reconcile.Request) (reconcile.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	a, err := c.authority(ctx)
	if err != nil {
		return reconcile.Result{}, err
	}
	if key.Namespace == "" {
		a.Fences, err = c.liveFences(ctx, a.Fences)
		if err != nil {
			return reconcile.Result{}, err
		}
		return c.refresh(ctx, a)
	}
	index := c.index.Load()
	if index == nil || index.targets[key.Namespace] == nil {
		return reconcile.Result{}, nil
	}
	target := index.targets[key.Namespace]
	catalog, err := target.read(ctx, c.registry)
	if errors.Is(err, errStaleBinding) {
		// Final deletes need not have a deletion timestamp. Refresh the
		// graph immediately, even if the watch still had the old UID.
		select {
		case c.dispatch <- projectionEvent(""):
		case <-ctx.Done():
			return reconcile.Result{}, ctx.Err()
		}
	}
	if err != nil {
		return reconcile.Result{}, err
	}
	a.Fences = target.scope(a.Fences)
	i, err := discoverFrom(ctx, c.registry, a, c.uid, time.Now(), catalog)
	if err != nil {
		return reconcile.Result{}, err
	}
	now := time.Now()
	delay := i.recheck(now)
	stable, err := i.Step(ctx, c.registry, now)
	if err != nil {
		return reconcile.Result{}, err
	}
	if !stable {
		return reconcile.Result{RequeueAfter: max(time.Millisecond, min(100*time.Millisecond, delay-time.Since(now)))}, nil
	}
	// Keep a request's exact deadline even if a busy audit is delayed.
	// Returning an error would discard RequeueAfter in controller-runtime.
	if i.bindingErr != nil {
		klog.ErrorS(i.bindingErr, "Mesh binding pending", "receiver", key.Namespace)
		delay = min(delay, 5*time.Second)
	}
	if delay < 5*time.Minute {
		return reconcile.Result{RequeueAfter: max(time.Millisecond, delay-time.Since(now))}, nil
	}
	return reconcile.Result{}, nil
}

// Only a bound request can contribute a grant. Check both snapshots so
// withdrawal, revocation and name reuse also wake the projection queue.
// Delete and generic events always trigger a fresh check.
func meshRequestEvents() predicate.Funcs {
	bound := func(obj client.Object) bool {
		u, ok := obj.(*unstructured.Unstructured)
		if !ok {
			return true
		}
		phase, _, err := unstructured.NestedString(u.Object, "status", "issuance", "phase")
		return err != nil || phase == "Bound" || phase == "Revoked"
	}
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool { return bound(e.Object) },
		UpdateFunc: func(e event.UpdateEvent) bool { return bound(e.ObjectOld) || bound(e.ObjectNew) },
	}
}

// Run shares a single request informer between per-request processing and
// receiver-scoped projection. Authority and cleanup always use live reads.
func Run(ctx context.Context, cfg *rest.Config, uid types.UID) error {
	return runManager(ctx, cfg, uid, "", access.Executor)
}

func RunEnrolled(ctx context.Context, cfg *rest.Config, uid, account types.UID) {
	// The NP writer is available before os-framework. Retry enrollment
	// independently, and rebuild namespaced watches on a scope change.
	for revision := 0; ctx.Err() == nil; revision++ {
		name := fmt.Sprintf("%s-mesh-%d", access.Executor, revision)
		if err := runManager(ctx, cfg, uid, account, name); err != nil && ctx.Err() == nil {
			klog.V(2).InfoS("Mesh registration pending", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func runManager(ctx context.Context, cfg *rest.Config, uid, account types.UID, controllerName string) error {
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	c := &runtimeController{uid: uid, registry: access.Registry{Client: k, Dynamic: dc}}
	ctx, c.restart = context.WithCancel(ctx)
	defer c.restart()
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	identity, err := k.AuthenticationV1().SelfSubjectReviews().Create(initCtx, &authentication.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return err
	}
	user := identity.Status.UserInfo
	if user.Username != "system:serviceaccount:"+access.Namespace+":"+access.Executor || user.UID == "" || (account != "" && account != types.UID(user.UID)) {
		return fmt.Errorf("expected dedicated executor identity")
	}
	c.executor = types.UID(user.UID)
	a, err := c.authority(initCtx)
	if err != nil {
		return err
	}
	live, err := c.liveFences(initCtx, a.Fences)
	if err != nil {
		return err
	}
	managed := map[string]cache.Config{}
	for ns := range live {
		managed[ns] = cache.Config{}
	}
	protected := map[string]cache.Config{access.Namespace: {}}
	byObject := map[client.Object]cache.ByObject{}
	var watches []client.Object
	watch := func(gvk schema.GroupVersionKind, namespaces map[string]cache.Config) {
		obj := &metav1.PartialObjectMetadata{}
		obj.SetGroupVersionKind(gvk)
		watches = append(watches, obj)
		byObject[obj] = cache.ByObject{Namespaces: namespaces}
	}
	for _, kind := range []string{"Pod", "ServiceAccount", "Service"} {
		watch(core.SchemeGroupVersion.WithKind(kind), managed)
	}
	for _, kind := range []string{"Deployment", "ReplicaSet", "StatefulSet"} {
		watch(apps.SchemeGroupVersion.WithKind(kind), managed)
	}
	daemons := map[string]cache.Config{}
	for name := range c.daemons {
		if ns, ok := managed[name]; ok {
			daemons[name] = ns
		}
	}
	if len(daemons) > 0 {
		watch(apps.SchemeGroupVersion.WithKind("DaemonSet"), daemons)
	}
	watch(discovery.SchemeGroupVersion.WithKind("EndpointSlice"), managed)
	watch(net.SchemeGroupVersion.WithKind("NetworkPolicy"), managed)
	watch(access.Applications.GroupVersion().WithKind("Application"), nil)
	gv := schema.GroupVersion{Group: access.Group, Version: access.Version}
	watch(gv.WithKind("AppCapabilitySet"), protected)
	watch(gv.WithKind("AppAccessPolicy"), protected)
	request := &unstructured.Unstructured{}
	request.SetGroupVersionKind(gv.WithKind("AppAccessRequest"))
	// Keep only event routing data. Never cache request purposes or use
	// informer data for an authorization decision.
	byObject[request] = cache.ByObject{Namespaces: protected, Transform: func(obj any) (any, error) {
		if u, ok := obj.(*unstructured.Unstructured); ok {
			delete(u.Object, "spec")
			u.SetManagedFields(nil)
			u.SetAnnotations(nil)
		}
		return obj, nil
	}}
	for kind, gvr := range meshResources {
		watch(gvr.GroupVersion().WithKind(kind), managed)
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Cache:   cache.Options{ByObject: byObject, ReaderFailOnMissingInformer: true},
		Metrics: metrics.Options{BindAddress: "0"}, HealthProbeBindAddress: "0",
	})
	if err != nil {
		return err
	}
	c.dispatch = make(chan event.GenericEvent, 1)
	c.dispatch <- projectionEvent("")
	b := ctrl.NewControllerManagedBy(mgr).Named(controllerName).
		WithOptions(controller.Options{MaxConcurrentReconciles: 3}).
		WatchesRawSource(source.Channel(c.dispatch, &handler.EnqueueRequestForObject{}))
	route := func(kind string) handler.EventHandler {
		// Metadata-only informers can report PartialObjectMetadata as the
		// event kind. Route by the registered watch instead.
		return handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
			return c.route(kind, obj)
		})
	}
	for _, obj := range watches {
		kind := obj.GetObjectKind().GroupVersionKind().Kind
		enqueue := route(kind)
		if kind == "AppAccessPolicy" {
			// Reporting Applied/Blocked must not enqueue the entire receiver.
			b = b.WatchesMetadata(obj, enqueue, builder.WithPredicates(predicate.GenerationChangedPredicate{}))
			continue
		}
		b = b.WatchesMetadata(obj, enqueue)
	}
	b = b.Watches(request, route("AppAccessRequest"), builder.WithPredicates(meshRequestEvents()))
	if err = b.Complete(c); err != nil {
		return err
	}
	worker := access.RequestReconciler{Registry: c.registry, Installation: uid, Executor: c.executor}
	if err = ctrl.NewControllerManagedBy(mgr).Named(controllerName+"-requests").
		Watches(request, &handler.EnqueueRequestForObject{}).Complete(worker); err != nil {
		return err
	}
	err = mgr.Start(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}
