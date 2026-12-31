package projection

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const receiverRole = "olares-mesh-receiver"

func CapabilitySet() *unstructured.Unstructured {
	o := new(unstructured.Unstructured)
	o.SetAPIVersion(access.Group + "/" + access.Version)
	o.SetKind("AppCapabilitySet")
	return o
}

// BindReceivers runs in app-service. The traffic controller cannot grant
// itself RBAC. A declaration nominates a namespace only after network handoff.
func BindReceivers(mgr ctrl.Manager, pin types.UID) error {
	b := receiverBindings{mgr.GetClient(), mgr.GetAPIReader(), pin}
	enqueue := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
		var name string
		switch o := obj.(type) {
		case *unstructured.Unstructured:
			name = value(o, "spec", "target", "namespace")
		case *rbac.RoleBinding:
			if o.Name == receiverRole {
				name = o.Namespace
			}
		}
		if name == "" || name == access.Namespace {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: name}}}
	})
	return ctrl.NewControllerManagedBy(mgr).Named("mesh-receiver-binding").
		Watches(CapabilitySet(), enqueue, builder.WithPredicates(predicate.GenerationChangedPredicate{})).Watches(&rbac.RoleBinding{}, enqueue).Complete(b)
}

type receiverBindings struct {
	client.Client
	live client.Reader
	pin  types.UID
}

func (b receiverBindings) Reconcile(ctx context.Context, req reconcile.Request) (ctrl.Result, error) {
	name := req.Name
	if b.pin == "" || name == access.Namespace || name == "" {
		return ctrl.Result{}, nil
	}
	var ns core.Namespace
	if err := b.live.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
		if apierrors.IsNotFound(err) {
			// A release may precede its target. Only retry while nominated.
			pending, err := b.nominated(ctx, name)
			if err == nil && pending {
				return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
			}
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, err
	}
	if ns.DeletionTimestamp != nil {
		return ctrl.Result{}, nil
	}
	var current rbac.RoleBinding
	err := b.live.Get(ctx, client.ObjectKey{Namespace: name, Name: receiverRole}, &current)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	exists := err == nil
	wanted := rbac.RoleBinding{
		ObjectMeta: meta.ObjectMeta{Name: receiverRole, Namespace: name, Annotations: map[string]string{
			access.Installation: string(b.pin), access.Group + "/namespace-uid": string(ns.UID),
		}},
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: receiverRole},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: access.Namespace, Name: access.Executor}},
	}
	if exists && (current.RoleRef != wanted.RoleRef || !slices.Equal(current.Subjects, wanted.Subjects) ||
		current.Annotations[access.Installation] != string(b.pin) || current.Annotations[access.Group+"/namespace-uid"] != string(ns.UID) || len(current.OwnerReferences) != 0) {
		return ctrl.Result{}, fmt.Errorf("foreign receiver binding in %s", name)
	}
	nominated, err := b.nominated(ctx, name)
	if err != nil {
		return ctrl.Result{}, err
	}
	if nominated {
		if ns.UID == "" || ns.Status.Phase != core.NamespaceActive || ns.Annotations[access.Installation] != string(b.pin) || ns.Labels[access.Group+"/network-uid"] != string(ns.UID) {
			return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}
		if exists {
			return ctrl.Result{}, nil
		}
		// Preserve the installer's early bootstrap bindings.
		var early rbac.RoleBinding
		err = b.live.Get(ctx, client.ObjectKey{Namespace: name, Name: "olares-mesh-writer"}, &early)
		if err == nil && early.DeletionTimestamp == nil && early.Annotations[access.Installation] == string(b.pin) && early.RoleRef.Kind == "ClusterRole" && early.RoleRef.Name == early.Name && slices.Equal(early.Subjects, wanted.Subjects) {
			return ctrl.Result{}, nil
		}
		if err != nil && !apierrors.IsNotFound(err) {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, b.Create(ctx, &wanted)
	}
	// Existing network-writer bindings retain list/delete for revocation.
	if exists {
		return ctrl.Result{}, client.IgnoreNotFound(b.Delete(ctx, &current, client.Preconditions{UID: &current.UID, ResourceVersion: &current.ResourceVersion}))
	}
	return ctrl.Result{}, nil
}

func (b receiverBindings) nominated(ctx context.Context, name string) (bool, error) {
	var sets unstructured.UnstructuredList
	sets.SetAPIVersion(access.Group + "/" + access.Version)
	sets.SetKind("AppCapabilitySetList")
	if err := b.live.List(ctx, &sets, client.InNamespace(access.Namespace)); err != nil {
		return false, err
	}
	if sets.GetContinue() != "" || (sets.GetRemainingItemCount() != nil && *sets.GetRemainingItemCount() != 0) {
		return false, fmt.Errorf("incomplete receiver inventory")
	}
	for n := range sets.Items {
		o := &sets.Items[n]
		target, e := access.Target(o)
		if e != nil || target.Workload == nil || target.Namespace != name || !ownedDeclaration(o, "AppCapabilitySet", b.pin) {
			continue
		}
		return true, nil
	}
	return false, nil
}
