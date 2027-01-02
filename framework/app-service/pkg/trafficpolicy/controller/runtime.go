package controller

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const sourceIndex = "network.source"

type workloadPin struct{ namespace, workload types.UID }

type readiness struct {
	mu       sync.Mutex
	success  map[string]time.Time
	swept    sync.Map
	verified sync.Map
}

func (r *readiness) record(name string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.success == nil {
		r.success = map[string]time.Time{}
	}
	if ok {
		r.success[name] = time.Now()
	} else {
		r.success[name] = time.Time{}
	}
}

func (r *readiness) invalidate(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, known := r.success[name]; known {
		r.success[name] = time.Time{}
	}
}

func (r *readiness) check(_ *http.Request) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.success) == 0 {
		return errors.New("no verified baselines")
	}
	for _, last := range r.success {
		if time.Since(last) > 2*time.Minute {
			return errors.New("network baseline pending")
		}
	}
	return nil
}

func sources(obj client.Object) []string {
	cm := obj.(*core.ConfigMap)
	if !strings.HasPrefix(cm.Name, prefix) {
		return nil
	}
	inv, err := parse(cm)
	if err != nil {
		return nil
	}
	keys := []string{strings.TrimPrefix(cm.Name, prefix)}
	for _, src := range inv.Dependencies {
		keys = append(keys, src.Namespace)
	}
	if inv.Workload != "" || inv.Owner != "" || strings.HasPrefix(cm.Name, prefix+"os-") || inv.Wizard != nil || len(inv.WebhookHosts)+len(inv.ProbeHosts) > 0 {
		keys = append(keys, "@nodes")
	}
	return keys
}

func (c *Controller) affected(ctx context.Context, obj client.Object) []reconcile.Request {
	if p, ok := obj.(*net.NetworkPolicy); ok {
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: Control, Name: prefix + p.Namespace}}}
	}
	key := obj.GetName()
	if _, ok := obj.(*core.Node); ok {
		key = "@nodes"
	}
	var plans core.ConfigMapList
	if err := c.List(ctx, &plans, client.InNamespace(Control), client.MatchingFields{sourceIndex: key}); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Cannot index affected network inventories")
		return nil
	}
	requests := make([]reconcile.Request, 0, len(plans.Items))
	for i := range plans.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&plans.Items[i])})
	}
	enqueue := func(name string) {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKey{Namespace: Control, Name: prefix + name}})
	}
	switch o := obj.(type) {
	case *core.Node:
		for name := range c.release.namespaces {
			enqueue(name)
		}
	case *core.Namespace:
		if c.release.namespaces[key] != "" || key == "os-gpu" {
			enqueue(key)
		}
		if o.Annotations[RuntimeTenant] != "" || o.Annotations[Installation] != "" && o.Labels["bytetrade.io/ns-owner"] != "" {
			for _, name := range platforms {
				enqueue(name)
			}
		}
	}
	return requests
}

func protectedReceiver(context.Context, client.Object) []reconcile.Request {
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: Control, Name: prefix + "os-protected"}}}
}

func requestsCredentials(o client.Object) bool {
	a, ok := o.(*app.Application)
	return ok && a.Spec.Credentials != nil
}

var credentialsChanged = predicate.Funcs{
	CreateFunc: func(e event.CreateEvent) bool { return requestsCredentials(e.Object) },
	DeleteFunc: func(e event.DeleteEvent) bool { return requestsCredentials(e.Object) },
	UpdateFunc: func(e event.UpdateEvent) bool {
		return requestsCredentials(e.ObjectOld) != requestsCredentials(e.ObjectNew)
	},
}

const (
	networkWorkers = 4
	// The manager can create a separate REST client per resource type.
	// Smaller per-client bursts reduce simultaneous reads during startup.
	networkBurst    = 20
	projectionBurst = 80
)

// Every NetworkPolicy mutation revalidates live namespace and executor identities.
// Give TPC clients room for bootstrap without overriding caller limits.
func controllerConfig(cfg *rest.Config, burst int) *rest.Config {
	out := rest.CopyConfig(cfg)
	if out.RateLimiter == nil && out.QPS == 0 {
		out.QPS = 40
		if out.Burst == 0 {
			out.Burst = burst
		}
	}
	return out
}

// Run uses controller-runtime's cache sync, rate-limited work queue and Lease election.
func Run(ctx context.Context, cfg *rest.Config, installation, account types.UID) error {
	if cfg == nil || installation == "" || account == "" {
		return errors.New("missing network controller identity")
	}
	scoped := map[client.Object]cache.ByObject{
		&core.ConfigMap{}: {Namespaces: map[string]cache.Config{Control: {}}},
	}
	mode := os.Getenv("TRAFFIC_ACCESS_MODE")
	if mode != "" {
		if mode != "manual" && mode != "automatic" {
			return errors.New("invalid mesh approval mode")
		}
		for _, kind := range []string{"AppAccessRequest", "AppCapabilitySet", "AppAccessPolicy"} {
			req := new(unstructured.Unstructured)
			req.SetAPIVersion(access.Group + "/" + access.Version)
			req.SetKind(kind)
			scoped[req] = cache.ByObject{Namespaces: map[string]cache.Config{Control: {}}}
		}
	}
	networkCfg := controllerConfig(cfg, networkBurst)
	mgr, err := ctrl.NewManager(networkCfg, ctrl.Options{
		LeaderElection: true, LeaderElectionID: network.Executor, LeaderElectionNamespace: Control,
		HealthProbeBindAddress: ":8081", Metrics: server.Options{BindAddress: "0"},
		Cache: cache.Options{ByObject: scoped},
	})
	if err != nil {
		return err
	}
	c := &Controller{nodes: mgr.GetCache(), Client: mgr.GetClient(), Live: mgr.GetAPIReader(), Installation: installation, Account: account}
	if mode != "" {
		if err := c.configureRelease(os.Getenv("TRAFFIC_NAMESPACES"), os.Getenv("TRAFFIC_WIZARD")); err != nil {
			return err
		}
	}
	if err = mgr.GetFieldIndexer().IndexField(ctx, &core.ConfigMap{}, sourceIndex, sources); err != nil {
		return err
	}
	if err = mgr.AddReadyzCheck("baseline", c.status.check); err != nil {
		return err
	}
	mapEvent := handler.EnqueueRequestsFromMapFunc(c.affected)
	baseline := ctrl.NewControllerManagedBy(mgr).Named("network-baseline").For(&core.ConfigMap{}).
		Watches(&net.NetworkPolicy{}, mapEvent).Watches(&core.Namespace{}, mapEvent).Watches(&core.Node{}, mapEvent, builder.WithPredicates(predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		a, b := e.ObjectOld.(*core.Node), e.ObjectNew.(*core.Node)
		return a.UID != b.UID || !a.DeletionTimestamp.Equal(b.DeletionTimestamp) ||
			!slices.Equal(a.Status.Addresses, b.Status.Addresses) || a.Spec.PodCIDR != b.Spec.PodCIDR || !slices.Equal(a.Spec.PodCIDRs, b.Spec.PodCIDRs) ||
			a.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"] != b.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"] ||
			a.Annotations["projectcalico.org/IPv4Address"] != b.Annotations["projectcalico.org/IPv4Address"]
	}})).
		WithOptions(controller.Options{MaxConcurrentReconciles: networkWorkers})
	if mode != "" {
		if err = app.AddToScheme(mgr.GetScheme()); err != nil {
			return err
		}
		baseline = baseline.Watches(&app.Application{}, handler.EnqueueRequestsFromMapFunc(protectedReceiver), builder.WithPredicates(credentialsChanged))
	}
	if err = baseline.Complete(c); err != nil {
		return err
	}
	if mode != "" {
		sc := runtime.NewScheme()
		for _, add := range []func(*runtime.Scheme) error{scheme.AddToScheme, app.AddToScheme, iam.AddToScheme, srr.AddToScheme} {
			if err := add(sc); err != nil {
				return err
			}
		}
		live, err := client.New(networkCfg, client.Options{Scheme: sc, HTTPClient: mgr.GetHTTPClient()})
		if err != nil {
			return err
		}
		// Share the transport. Keep distinct rate limits for workload verification,
		// Mesh writes (including takeover) and access declarations/status.
		projectionCfg := controllerConfig(cfg, projectionBurst)
		k, err := kubernetes.NewForConfigAndClient(projectionCfg, mgr.GetHTTPClient())
		if err != nil {
			return err
		}
		mesh, err := dynamic.NewForConfigAndClient(projectionCfg, mgr.GetHTTPClient())
		if err != nil {
			return err
		}
		declarations, err := dynamic.NewForConfigAndClient(projectionCfg, mgr.GetHTTPClient())
		if err != nil {
			return err
		}
		// Admission prevents new outside writers after takeover. Repeat the
		// inventory on a new leader, namespace generation or plan revision.
		c.reader = live
		restore := make(chan event.GenericEvent, 32)
		c.sweep = func(ctx context.Context, cm *core.ConfigMap, t network.Binding) error {
			ns := t.Namespace.Name
			revision := sweepRevision(cm, t)
			if prior, _ := c.status.swept.Load(ns); prior == revision {
				return nil
			}
			store := projection.Store{Client: mesh, Namespace: ns, UID: t.UID, Installation: installation, Check: func(ctx context.Context) error { return c.check(ctx, cm, t) }}
			store.Restore = func() error {
				select {
				case restore <- event.GenericEvent{Object: t.Namespace}:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if err := store.PruneLegacy(ctx); err != nil {
				return err
			}
			c.status.swept.Store(ns, revision)
			return nil
		}
		c.wizardOwner = func(ctx context.Context, t network.Binding) (types.UID, error) {
			var user iam.User
			if err := live.Get(ctx, client.ObjectKey{Name: t.Owner}, &user); err != nil {
				return "", err
			}
			if user.UID == "" || user.DeletionTimestamp != nil {
				return "", errors.New("invalid activation owner")
			}
			if user.Annotations["bytetrade.io/wizard-status"] != "completed" {
				return user.UID, nil
			}
			if user.Annotations["bytetrade.io/owner-role"] != "owner" {
				return "", nil
			}
			removed, err := network.RetireWizard(ctx, k, t, installation, user.UID)
			if removed {
				c.status.swept.Delete(t.Namespace.Name)
			}
			return "", err
		}
		c.activation = func(ctx context.Context, in network.Inputs, owner types.UID, open bool) (bool, error) {
			return network.SyncWizard(ctx, k, mesh, in, installation, owner, open)
		}
		c.enroll = func(ctx context.Context, t network.Binding) error {
			return routecontrol.EnrollSystem(ctx, live, t.Namespace, installation, t.Owner)
		}
		c.stage = func(ctx context.Context, cm *core.ConfigMap) error {
			return routecontrol.StagePrivate(ctx, live, cm, installation)
		}
		requests := access.RequestReconciler{
			Registry:     access.Registry{Client: k, Dynamic: declarations},
			Installation: installation, Executor: account, Automatic: mode == "automatic",
		}
		if err := projection.Register(mgr, mesh, requests, c.release.namespaces, projection.Scope{Receiver: c.receiver, Tenants: c.meshTenants, Restore: restore}); err != nil {
			return err
		}
	}
	return mgr.Start(ctx)
}
