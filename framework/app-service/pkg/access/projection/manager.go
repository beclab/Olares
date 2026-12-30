package projection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// The observer and writer Roles are scoped to these two system namespaces.
// Independent of the application release, including when it is still empty.
var receiverNamespaces = []string{"os-framework", "os-protected"}

type Worker struct {
	access.RequestReconciler
	mesh                     dynamic.Interface
	sources                  map[string]types.UID
	projection               string
	tenants                  func(context.Context) (map[string]types.UID, error)
	declarations, candidates client.Reader
	swept                    *sync.Map
}

func Register(mgr ctrl.Manager, mesh dynamic.Interface, installation, executor types.UID, automatic bool, sources map[string]types.UID, tenants func(context.Context) (map[string]types.UID, error)) error {
	// Reuse the Mesh client used for takeover. Declarations and status share
	// a separate budget so bursts of Mesh writes cannot exhaust it.
	if mesh == nil {
		return errors.New("missing mesh client")
	}
	cfg, httpClient := mgr.GetConfig(), mgr.GetHTTPClient()
	d, err := dynamic.NewForConfigAndClient(cfg, httpClient)
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfigAndClient(cfg, httpClient)
	if err != nil {
		return err
	}
	r := access.RequestReconciler{Registry: access.Registry{Client: k, Dynamic: d}, Installation: installation, Executor: executor, Automatic: automatic}
	req := new(unstructured.Unstructured)
	req.SetAPIVersion(access.Group + "/" + access.Version)
	req.SetKind("AppAccessRequest")
	if err := ctrl.NewControllerManagedBy(mgr).Named("access-request").For(req).Complete(r); err != nil {
		return err
	}
	w := Worker{RequestReconciler: r, mesh: mesh, sources: sources, tenants: tenants, declarations: mgr.GetCache(), candidates: mgr.GetAPIReader(), swept: &sync.Map{}}
	w.projection = os.Getenv("TRAFFIC_PROJECTION")
	if len(w.projection) != 64 {
		return fmt.Errorf("missing traffic release revision")
	}
	var keys []reconcile.Request
	for _, ns := range receiverNamespaces {
		if sources[ns] == "" {
			return fmt.Errorf("missing receiver namespace %s", ns)
		}
		keys = append(keys, reconcile.Request{NamespacedName: types.NamespacedName{Name: ns, Namespace: access.Namespace}})
	}
	enqueue := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		// The installation key set also seeds reconciliation on leader change
		// when no declarations or tenant workloads have arrived yet.
		if _, ok := o.(*core.ConfigMap); ok && o.GetName() != "shared-user-auth-jwks" && !strings.HasPrefix(o.GetName(), "network-user-space-") {
			return nil
		}
		return keys
	})
	ctl := ctrl.NewControllerManagedBy(mgr).Named("mesh-projection").Watches(&core.ConfigMap{}, enqueue)
	for _, kind := range []string{"AppCapabilitySet", "AppAccessPolicy", "AppAccessRequest"} {
		obj := req.DeepCopy()
		obj.SetKind(kind)
		ctl = ctl.Watches(obj, enqueue)
	}
	// The two independent targets must not block one another during bootstrap.
	return ctl.WithOptions(controller.Options{MaxConcurrentReconciles: len(receiverNamespaces)}).Complete(w)
}

// Rebuild from the Helm declarations and live identities on each pass.
// Store retains deny listeners even after the last declaration disappears.
func (w Worker) Reconcile(ctx context.Context, key reconcile.Request) (reconcile.Result, error) {
	name := key.Name
	if key.Namespace != access.Namespace || !slices.Contains(receiverNamespaces, name) {
		return reconcile.Result{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	plan := Installation{Namespace: name, UID: w.sources[name], Sources: maps.Clone(w.sources)}
	check := func(ctx context.Context) error {
		if _, err := w.Registry.VerifyExecutor(ctx, w.Installation, w.Executor); err != nil {
			return err
		}
		ns, err := w.Registry.Client.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if ns.UID != plan.UID || ns.DeletionTimestamp != nil || ns.Annotations[access.Installation] != string(w.Installation) || ns.Labels[access.Group+"/network-uid"] != string(plan.UID) {
			return fmt.Errorf("replaced mesh namespace")
		}
		return nil
	}
	store := Store{Client: w.mesh, Namespace: name, UID: plan.UID, Installation: w.Installation, Check: check}
	if err := check(ctx); err != nil {
		return reconcile.Result{}, err
	}
	var out Output
	observeErr := w.resolve(ctx, &plan)
	plan.reserveJWKS()
	if observeErr == nil {
		observeErr = plan.enroll(ctx, w.Registry, w.Installation)
	}
	if observeErr == nil && len(plan.Pins) > 0 {
		observeErr = plan.attachRequests(ctx, w.Registry, w.Installation, w.candidates)
	}
	if observeErr == nil {
		out, observeErr = plan.desired(ctx, w.Registry, w.Installation, w.Executor)
	}
	if observeErr == nil && name == "os-framework" {
		provider, e := w.provider(ctx, &plan, &out)
		observeErr = e
		out.Mesh = append(out.Mesh, provider...)
	}
	var err error
	if observeErr != nil {
		out = Output{}
		out.Mesh, err = Servers(plan.Listeners)
		if err != nil {
			return reconcile.Result{}, errors.Join(err, observeErr, plan.invalidate(ctx, w.Registry, out))
		}
	}
	store.takeover = observeErr == nil && w.swept != nil && (name == "os-framework" || name == "os-protected")
	store.startup = out.startup
	var statusErr error
	store.observe = func(live, want meshObjects) {
		plan.ready = out.readiness(live, want)
		statusErr = plan.invalidate(ctx, w.Registry, out)
	}
	done, err := store.Apply(ctx, out.Mesh)
	if err != nil || statusErr != nil {
		if plan.ready == nil && check(ctx) == nil {
			statusErr = plan.invalidate(ctx, w.Registry, Output{})
		}
		return reconcile.Result{}, errors.Join(err, observeErr, statusErr)
	}
	if !done {
		return reconcile.Result{RequeueAfter: 250 * time.Millisecond}, nil
	}
	if observeErr != nil {
		return reconcile.Result{}, observeErr
	}
	if err := check(ctx); err != nil {
		return reconcile.Result{}, err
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
	return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
}
