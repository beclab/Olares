package projection

import (
	"context"
	"fmt"
	"maps"
	"os"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apps "k8s.io/api/apps/v1"
	authentication "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

type runtimeController struct {
	registry access.Registry
	uid      types.UID
	executor types.UID
	spaces   map[string]types.UID
	restart  context.CancelFunc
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

func (c *runtimeController) load(ctx context.Context) (Installation, error) {

	a, err := c.registry.Guarded(ctx, c.uid)
	if err != nil {
		return Installation{}, err
	}
	if c.executor == "" || a.Writers[access.Executor] != c.executor {
		return Installation{}, fmt.Errorf("executor identity changed")
	}
	if len(a.Fences) == 0 {
		return Installation{}, fmt.Errorf("missing executor namespace")
	}
	spaces := map[string]types.UID{}
	for name, f := range a.Fences {
		spaces[name] = f.UID
	}
	if c.spaces == nil {
		c.spaces = spaces
	} else if !maps.Equal(c.spaces, spaces) {
		if c.restart != nil {
			c.restart()
		}
		return Installation{}, fmt.Errorf("installation scope changed; restart required")
	}
	return discover(ctx, c.registry, a, c.uid, time.Now())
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

func (c *runtimeController) Reconcile(ctx context.Context, _ reconcile.Request) (reconcile.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	i, err := c.load(ctx)
	if err != nil {
		return reconcile.Result{}, err
	}
	now := time.Now()
	stable, err := i.Step(ctx, c.registry, now)
	if err != nil {
		return reconcile.Result{}, err
	}
	if !stable {
		return reconcile.Result{RequeueAfter: 100 * time.Millisecond}, nil
	}
	delay := i.recheck(now)
	delay = min(delay, 30*time.Second)
	return reconcile.Result{RequeueAfter: max(time.Millisecond, delay-time.Since(now))}, i.bindingErr
}

// Run watches metadata only. Authorization and cleanup always use direct
// reads. Run a single executor per installation. One queue key serializes
// reconciliation inside that process.
func Run(ctx context.Context, cfg *rest.Config, uid types.UID) error {
	return runManager(ctx, cfg, uid, access.Executor)
}

func RunEnrolled(ctx context.Context, cfg *rest.Config, uid types.UID) {
	// The NP writer is available before os-framework. Retry enrollment
	// independently, and rebuild namespaced watches on a scope change.
	for revision := 0; ctx.Err() == nil; revision++ {
		name := fmt.Sprintf("%s-mesh-%d", access.Executor, revision)
		if err := runManager(ctx, cfg, uid, name); err != nil && ctx.Err() == nil {
			klog.V(2).InfoS("Mesh registration pending", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func runManager(ctx context.Context, cfg *rest.Config, uid types.UID, controllerName string) error {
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
	if user.Username != "system:serviceaccount:"+access.Namespace+":"+access.Executor || user.UID == "" {
		return fmt.Errorf("expected dedicated executor identity")
	}
	c.executor = types.UID(user.UID)
	if _, err = c.load(initCtx); err != nil {
		return err
	}
	managed := map[string]cache.Config{}
	for ns := range c.spaces {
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
	watch(discovery.SchemeGroupVersion.WithKind("EndpointSlice"), managed)
	watch(net.SchemeGroupVersion.WithKind("NetworkPolicy"), managed)
	watch(access.Applications.GroupVersion().WithKind("Application"), nil)
	for _, kind := range []string{"AppCapabilitySet", "AppAccessRequest", "AppAccessPolicy"} {
		watch(schema.GroupVersionKind{Group: access.Group, Version: access.Version, Kind: kind}, protected)
	}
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
	b := ctrl.NewControllerManagedBy(mgr).Named(controllerName)
	enqueue := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: access.Namespace, Name: access.Executor}}}
	})
	for _, obj := range watches {
		b = b.WatchesMetadata(obj, enqueue)
	}
	if err = b.Complete(c); err != nil {
		return err
	}
	err = mgr.Start(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}
