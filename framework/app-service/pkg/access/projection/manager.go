package projection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

// Scope links projection to the existing network enrollment authority.
type Scope struct {
	Receiver func(context.Context, *core.Namespace) (bool, error)
	Tenants  func(context.Context) (map[string]Tenant, error)
	Restore  <-chan event.GenericEvent
}

type Worker struct {
	access.RequestReconciler
	mesh                     dynamic.Interface
	sources                  map[string]types.UID
	projection               string
	tenants                  func(context.Context) (map[string]Tenant, error)
	declarations, candidates client.Reader
	swept                    *sync.Map
	receiver                 func(context.Context, *core.Namespace) (bool, error)
}

func Register(mgr ctrl.Manager, mesh dynamic.Interface, r access.RequestReconciler, sources map[string]types.UID, scope Scope) error {
	if mesh == nil || scope.Receiver == nil || r.Registry.Dynamic == nil || r.Registry.Client == nil {
		return errors.New("missing projection client")
	}
	req := new(unstructured.Unstructured)
	req.SetAPIVersion(access.Group + "/" + access.Version)
	req.SetKind("AppAccessRequest")
	if err := ctrl.NewControllerManagedBy(mgr).Named("access-request").For(req).Complete(r); err != nil {
		return err
	}
	w := Worker{RequestReconciler: r, mesh: mesh, sources: sources, tenants: scope.Tenants, receiver: scope.Receiver, declarations: mgr.GetCache(), candidates: mgr.GetAPIReader(), swept: &sync.Map{}}
	w.projection = os.Getenv("TRAFFIC_PROJECTION")
	if len(w.projection) != 64 {
		return fmt.Errorf("missing traffic release revision")
	}
	enqueue := handler.EnqueueRequestsFromMapFunc(w.targets)
	ctl := ctrl.NewControllerManagedBy(mgr).Named("mesh-projection").Watches(&core.ConfigMap{}, enqueue)
	if scope.Restore != nil {
		ctl = ctl.WatchesRawSource(source.Channel(scope.Restore, enqueue))
	}
	for _, kind := range []string{"AppCapabilitySet", "AppAccessPolicy", "AppAccessRequest"} {
		obj := req.DeepCopy()
		obj.SetKind(kind)
		ctl = ctl.Watches(obj, enqueue)
	}
	return ctl.WithOptions(controller.Options{MaxConcurrentReconciles: 4}).Complete(w)
}

// Only a nominated namespace is queued. Reconcile always checks enrollment
// against live objects, including when a stale event follows a reinstall.
func (w Worker) targets(ctx context.Context, obj client.Object) []reconcile.Request {
	one := func(ns string) []reconcile.Request {
		if ns == access.Namespace || len(validation.IsDNS1123Label(ns)) != 0 {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: access.Namespace, Name: ns}}}
	}
	switch o := obj.(type) {
	case *core.Namespace:
		return one(o.Name)
	case *core.ConfigMap:
		if o.Name == "shared-user-auth-jwks" {
			return one("os-framework")
		}
		if !strings.HasPrefix(o.Name, "network-user-space-") && !strings.HasPrefix(o.Name, "entry-user-space-") {
			return nil
		}
		// Tenant changes can affect any UserSpace template. Only look at
		// declared targets in the local cache, never list cluster namespaces.
		var list unstructured.UnstructuredList
		list.SetAPIVersion(access.Group + "/" + access.Version)
		list.SetKind("AppCapabilitySetList")
		if err := w.declarations.List(ctx, &list, client.InNamespace(access.Namespace)); err != nil {
			ctrl.LoggerFrom(ctx).Error(err, "Cannot list receiver declarations")
			return nil
		}
		names := map[string]bool{}
		for name := range w.sources {
			if LegacyTakeover(name) {
				names[name] = true
			}
		}
		for n := range list.Items {
			if ownedDeclaration(&list.Items[n], "AppCapabilitySet", w.Installation) {
				names[value(&list.Items[n], "spec", "target", "namespace")] = true
			}
		}
		var keys []reconcile.Request
		for name := range names {
			keys = append(keys, one(name)...)
		}
		return keys
	case *unstructured.Unstructured:
		switch o.GetKind() {
		case "AppCapabilitySet":
			if access.Standalone(o) || helmOwned(o, "os-framework", "os-framework") {
				return one(value(o, "spec", "target", "namespace"))
			}
		case "AppAccessRequest", "AppAccessPolicy":
			if o.GetKind() == "AppAccessRequest" && access.Standalone(o) {
				return one(o.GetLabels()[access.ReceiverNamespaceKey])
			}
			// Resolve references from the scoped cache. An untrusted request
			// label must never nominate an arbitrary namespace.
			if ref := value(o, "spec", "requestRef"); o.GetKind() == "AppAccessPolicy" && ref != "" {
				req := CapabilitySet()
				req.SetKind("AppAccessRequest")
				if w.declarations.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: ref}, req) != nil {
					return nil
				}
				o = req
			}
			target := value(o, "spec", "targetRef")
			if o.GetKind() == "AppAccessPolicy" {
				target = value(o, "spec", "system", "targetRef")
			}
			set := CapabilitySet()
			if target != "" && w.declarations.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: target}, set) == nil {
				return w.targets(ctx, set)
			}
		}
	}
	return nil
}

// Rebuild from the Helm declarations and live identities on each pass.
// Store retains deny listeners even after the last declaration disappears.
func (w Worker) Reconcile(ctx context.Context, key reconcile.Request) (reconcile.Result, error) {
	name := key.Name
	if key.Namespace != access.Namespace || name == access.Namespace || len(validation.IsDNS1123Label(name)) != 0 {
		return reconcile.Result{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	plan := Installation{Namespace: name, Sources: maps.Clone(w.sources)}
	var active bool
	var appName string
	check := func(ctx context.Context) error {
		if _, err := w.Registry.VerifyExecutor(ctx, w.Installation, w.Executor); err != nil {
			return err
		}
		ns, err := w.Registry.Client.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if uid := w.sources[name]; uid != "" && ns.UID != uid {
			return fmt.Errorf("replaced release namespace")
		}
		if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Annotations[access.Installation] != string(w.Installation) || ns.Labels[access.Group+"/network-uid"] != string(ns.UID) {
			return fmt.Errorf("unverified mesh namespace")
		}
		owner := ns.Labels["bytetrade.io/ns-owner"]
		eligible := w.sources[name] == ns.UID
		if w.receiver != nil {
			eligible, err = w.receiver(ctx, ns)
			if err != nil {
				return err
			}
		}
		if plan.UID == "" {
			plan.UID, plan.owner, active = ns.UID, owner, eligible
			appName = ns.Labels[constants.ApplicationNameLabel]
		}
		if ns.Labels[constants.ApplicationNameLabel] != appName || ns.UID != plan.UID || owner != plan.owner || active != eligible {
			return fmt.Errorf("replaced mesh namespace")
		}
		return nil
	}
	if err := check(ctx); err != nil {
		return reconcile.Result{}, err
	}
	store := Store{Client: w.mesh, Namespace: name, UID: plan.UID, Installation: w.Installation, Check: check}
	var out Output
	var observeErr error
	if active {
		observeErr = w.resolve(ctx, &plan)
	}
	// The gateway and kubelet keep using the original entry after the last
	// optional capability is removed. Only its pinned primary release qualifies.
	if observeErr == nil && active && appName != "" && plan.owner != "" {
		d, e := w.Registry.Client.AppsV1().Deployments(name).Get(ctx, appName, meta.GetOptions{})
		if e != nil && !access.MissingObject(e, "apps", "deployments", appName) && !(apierrors.IsForbidden(e) && len(plan.Pins) == 0) {
			return reconcile.Result{}, e
		}
		if e == nil && hasEntry(d) && d.Spec.Selector != nil && len(d.Spec.Selector.MatchExpressions) == 0 {
			observeErr = plan.entrances(Listener{Namespace: name, Workload: d.UID, Selector: d.Spec.Selector.MatchLabels}, d.Spec.Template)
		}
	}
	plan.reserveJWKS()
	if observeErr == nil {
		observeErr = plan.enroll(ctx, w.Registry, w.Installation)
	}
	if observeErr == nil && w.candidates != nil {
		if plan.receivers == nil {
			plan.receivers = map[types.UID]bool{}
		}
		observeErr = plan.attachRequests(ctx, w.Registry, w.Installation, w.candidates)
	}
	if observeErr == nil {
		out, observeErr = plan.desired(ctx, w.Registry, w.Installation, w.Executor)
	}
	if observeErr == nil && len(plan.overlays) > 0 {
		plan.preserveEntrances(&out)
		if name != "os-framework" && len(plan.probes) > 0 {
			nodes, e := w.Registry.Client.CoreV1().Nodes().List(ctx, meta.ListOptions{})
			if e != nil || !access.CompleteList(nodes) {
				return reconcile.Result{}, access.InventoryError("probe nodes", e)
			}
			out.addProbes(plan.probes, nodeNetworks(nodes))
		}
	}
	if active && observeErr == nil && name == "os-framework" {
		provider, e := w.provider(ctx, &plan, &out)
		observeErr = e
		out.Mesh = append(out.Mesh, provider...)
	}
	// Apply treats every missing grant as withdrawn. Retry an incomplete
	// observation without publishing, invalidating or pruning a partial plan.
	if observeErr != nil {
		if !access.RetryableAPIError(observeErr) {
			return reconcile.Result{}, errors.Join(observeErr, plan.invalidate(ctx, w.Registry, Output{}))
		}
		return reconcile.Result{}, observeErr
	}
	store.takeover = active && w.swept != nil && LegacyTakeover(name)
	store.startup = out.startup
	var statusErr error
	store.observe = func(live, want meshObjects) {
		plan.ready = out.readiness(live, want)
		statusErr = plan.invalidate(ctx, w.Registry, out)
	}
	done, err := store.Apply(ctx, out.Mesh)
	if err != nil || statusErr != nil {
		if plan.ready == nil && !access.RetryableAPIError(err) && check(ctx) == nil {
			statusErr = plan.invalidate(ctx, w.Registry, Output{})
		}
		return reconcile.Result{}, errors.Join(err, statusErr)
	}
	if !done {
		return reconcile.Result{RequeueAfter: 250 * time.Millisecond}, nil
	}
	if err := check(ctx); err != nil {
		return reconcile.Result{}, err
	}
	for _, publish := range plan.publishAfterApply {
		if err := publish(ctx); err != nil {
			return reconcile.Result{}, err
		}
	}
	// Network bootstrap runs before receiver discovery. Only retire legacy
	// receiver policies after reading back the replacement mesh projection.
	if store.takeover && len(plan.Listeners) > 0 {
		revision := string(plan.UID)
		if prev, _ := w.swept.Load(name); prev != revision {
			if err = store.PruneLegacy(ctx); err != nil {
				return reconcile.Result{}, err
			}
			w.swept.Store(name, revision)
		}
	}
	plan.projection = w.projection
	reported, err := plan.report(ctx, w.Registry, out.matched)
	if err != nil {
		return reconcile.Result{}, err
	}
	if !reported {
		return reconcile.Result{RequeueAfter: time.Second}, nil
	}
	if len(plan.Pins) == 0 && !plan.pending && !store.takeover && active {
		return reconcile.Result{}, nil
	}
	return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
}
