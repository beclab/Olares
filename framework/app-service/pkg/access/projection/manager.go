package projection

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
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
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/json"
)

const PlanPrefix = "mesh-"

type Worker struct {
	access.RequestReconciler
	candidates client.Reader
	swept      *sync.Map
}

func Register(mgr ctrl.Manager, installation, executor types.UID, automatic bool) error {
	d, err := dynamic.NewForConfig(mgr.GetConfig())
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfig(mgr.GetConfig())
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
	return ctrl.NewControllerManagedBy(mgr).Named("mesh-projection").For(&core.ConfigMap{}).Complete(Worker{RequestReconciler: r, candidates: mgr.GetAPIReader(), swept: &sync.Map{}})
}

// One inventory per receiver namespace. Retain its deny listeners even
// when a registration is missing or fails independent live verification.
func (w Worker) Reconcile(ctx context.Context, key reconcile.Request) (reconcile.Result, error) {
	name, ok := strings.CutPrefix(key.Name, PlanPrefix)
	if !ok || key.Namespace != access.Namespace || name == "" {
		return reconcile.Result{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmAPI := w.Registry.Client.CoreV1().ConfigMaps(access.Namespace)
	cm, err := cmAPI.Get(ctx, key.Name, meta.GetOptions{})
	if err != nil {
		return reconcile.Result{}, err
	}
	var plan Installation
	if issues, e := json.UnmarshalStrict([]byte(cm.Data["inventory"]), &plan); e != nil || len(issues) != 0 ||
		cm.UID == "" || cm.ResourceVersion == "" || cm.DeletionTimestamp != nil || cm.Annotations[access.Installation] != string(w.Installation) ||
		plan.Namespace != name || plan.UID == "" || len(plan.Listeners) == 0 {
		return reconcile.Result{}, fmt.Errorf("invalid mesh inventory")
	}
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
		latest, err := cmAPI.Get(ctx, key.Name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if latest.UID != cm.UID || latest.ResourceVersion != cm.ResourceVersion || latest.DeletionTimestamp != nil {
			return fmt.Errorf("mesh inventory changed")
		}
		return nil
	}
	store := Store{Client: w.Registry.Dynamic, Namespace: name, UID: plan.UID, Installation: w.Installation, Check: check}
	if err := check(ctx); err != nil {
		return reconcile.Result{}, err
	}
	var out Output
	observeErr := plan.enroll(ctx, w.Registry, w.Installation)
	if observeErr == nil && len(plan.Pins) > 0 {
		observeErr = plan.attachRequests(ctx, w.Registry, w.Installation, w.candidates)
	}
	if observeErr == nil {
		out, observeErr = plan.desired(ctx, w.Registry, w.Installation, w.Executor)
	}
	if observeErr != nil {
		out.Mesh, err = Servers(plan.Listeners)
		if err != nil {
			return reconcile.Result{}, errors.Join(err, observeErr)
		}
	}
	store.takeover = observeErr == nil && w.swept != nil && (name == "os-framework" || name == "os-protected")
	done, err := store.Apply(ctx, out.Mesh)
	if err != nil {
		return reconcile.Result{}, errors.Join(err, observeErr)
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
	if store.takeover {
		revision := string(cm.UID) + "/" + cm.ResourceVersion
		if prev, _ := w.swept.Load(name); prev != revision {
			if err = store.PruneLegacy(ctx); err != nil {
				return reconcile.Result{}, err
			}
			w.swept.Store(name, revision)
		}
	}
	plan.projection = fmt.Sprintf("%x", sha256.Sum256([]byte(cm.Data["inventory"])))
	reported, err := plan.report(ctx, w.Registry, out.matched)
	if err != nil {
		return reconcile.Result{}, err
	}
	if !reported {
		return reconcile.Result{RequeueAfter: time.Second}, nil
	}
	return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
}
