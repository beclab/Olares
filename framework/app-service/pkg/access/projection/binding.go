package projection

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	appsv1 "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const receiverRole = "olares-mesh-receiver"
const callerRole = "olares-mesh-caller"

// Only an administrator-approved exact source can nominate a namespace
// for read-only observation. An unreviewed request never grants RBAC.
func callerNamespaces(o *unstructured.Unstructured) map[string]bool {
	names := map[string]bool{}
	if !access.Standalone(o) {
		return names
	}
	defs, _, _ := unstructured.NestedSlice(o.Object, "spec", "capabilities")
	for _, v := range defs {
		def, _ := v.(map[string]any)
		rules, _ := def["allowedSources"].([]any)
		for _, item := range rules {
			rule, _ := item.(map[string]any)
			ns, _ := rule["namespace"].(string)
			// Platform observers are bound by the installer during handoff.
			if rule["type"] == "AppInstance" && ns != "" && !strings.HasPrefix(ns, "os-") {
				names[ns] = true
			}
		}
	}
	return names
}

func CapabilitySet() *unstructured.Unstructured {
	o := new(unstructured.Unstructured)
	o.SetAPIVersion(access.Group + "/" + access.Version)
	o.SetKind("AppCapabilitySet")
	return o
}

// BindReceivers runs in app-service. The traffic controller cannot grant
// itself RBAC. A declaration nominates a namespace only after network handoff.
func BindReceivers(mgr ctrl.Manager, pin types.UID) error {
	b := receiverBindings{mgr.GetClient(), mgr.GetAPIReader(), mgr.GetCache(), pin}
	enqueue := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
		var keys []reconcile.Request
		var name string
		caller := func(ns string) {
			keys = append(keys, reconcile.Request{NamespacedName: client.ObjectKey{Namespace: ns, Name: callerRole}})
		}
		switch o := obj.(type) {
		case *unstructured.Unstructured:
			name = value(o, "spec", "target", "namespace")
			for ns := range callerNamespaces(o) {
				caller(ns)
			}
		case *rbac.RoleBinding:
			if o.Name == callerRole {
				caller(o.Namespace)
			} else if o.Name == receiverRole {
				name = o.Namespace
			}
		}
		if name == "" || name == access.Namespace {
			return keys
		}
		return append(keys, reconcile.Request{NamespacedName: client.ObjectKey{Name: name}})
	})
	return ctrl.NewControllerManagedBy(mgr).Named("mesh-receiver-binding").
		Watches(CapabilitySet(), enqueue).Watches(&rbac.RoleBinding{}, enqueue).Complete(b)
}

type receiverBindings struct {
	client.Client
	live, declarations client.Reader
	pin                types.UID
}

func (b receiverBindings) Reconcile(ctx context.Context, req reconcile.Request) (ctrl.Result, error) {
	name, binding, role := req.Name, receiverRole, receiverRole
	caller := req.Namespace != "" && req.Name == callerRole
	if caller {
		name, binding, role = req.Namespace, callerRole, "olares-mesh-observer"
	}
	if b.pin == "" || name == access.Namespace || name == "" {
		return ctrl.Result{}, nil
	}
	var ns core.Namespace
	if err := b.live.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
		if apierrors.IsNotFound(err) {
			// A release may precede its target. Only retry while nominated.
			pending, err := b.nominated(ctx, &ns, name, caller, false)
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
	err := b.live.Get(ctx, client.ObjectKey{Namespace: name, Name: binding}, &current)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	exists := err == nil
	wanted := rbac.RoleBinding{
		ObjectMeta: meta.ObjectMeta{Name: binding, Namespace: name, Annotations: map[string]string{
			access.Installation: string(b.pin), access.Group + "/namespace-uid": string(ns.UID),
		}},
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: access.Namespace, Name: access.Executor}},
	}
	if exists && (current.RoleRef != wanted.RoleRef || !slices.Equal(current.Subjects, wanted.Subjects) ||
		current.Annotations[access.Installation] != string(b.pin) || current.Annotations[access.Group+"/namespace-uid"] != string(ns.UID) || len(current.OwnerReferences) != 0) {
		return ctrl.Result{}, fmt.Errorf("foreign receiver binding in %s", name)
	}
	nominated, err := b.nominated(ctx, &ns, name, caller, false)
	if err != nil {
		return ctrl.Result{}, err
	}
	if nominated {
		if ns.UID == "" || ns.Status.Phase != core.NamespaceActive || ns.Annotations[access.Installation] != string(b.pin) || ns.Labels[access.Group+"/network-uid"] != string(ns.UID) {
			return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}
		if caller && (ns.Labels["applications.app.bytetrade.io/name"] == "" || ns.Labels["applications.app.bytetrade.io/install_user"] == "") {
			return ctrl.Result{}, fmt.Errorf("unverified application caller")
		}
		if exists {
			if !caller && ns.Labels[constants.ApplicationNameLabel] != "" {
				// Helm upgrades may restore the original proxy annotations.
				return ctrl.Result{RequeueAfter: time.Minute}, nil
			}
			return ctrl.Result{}, nil
		}
		if caller {
			return ctrl.Result{}, b.Create(ctx, &wanted)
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
	// A stale cache miss must not remove a live binding.
	if exists {
		if keep, err := b.nominated(ctx, &ns, name, caller, true); err != nil || keep {
			return ctrl.Result{}, err
		}
		if !caller && ns.Labels[constants.ApplicationNameLabel] != "" {
			var d appsv1.Deployment
			err := b.live.Get(ctx, client.ObjectKey{Namespace: name, Name: ns.Labels[constants.ApplicationNameLabel]}, &d)
			if err != nil && !apierrors.IsNotFound(err) {
				return ctrl.Result{}, err
			}
			if err == nil && hasEntry(&d) {
				return ctrl.Result{}, nil
			}
		}
		return ctrl.Result{}, client.IgnoreNotFound(b.Delete(ctx, &current, client.Preconditions{UID: &current.UID, ResourceVersion: &current.ResourceVersion}))
	}
	return ctrl.Result{}, nil
}

func (b receiverBindings) nominated(ctx context.Context, ns *core.Namespace, name string, caller, confirmRemoval bool) (bool, error) {
	var sets unstructured.UnstructuredList
	sets.SetAPIVersion(access.Group + "/" + access.Version)
	sets.SetKind("AppCapabilitySetList")
	reader := b.declarations
	if confirmRemoval {
		reader = b.live
	}
	if err := reader.List(ctx, &sets, client.InNamespace(access.Namespace)); err != nil {
		return false, err
	}
	// controller-runtime stamps even unlimited informer lists with a
	// continuation sentinel. Only the direct API read can be paginated.
	if confirmRemoval && (sets.GetContinue() != "" || sets.GetRemainingItemCount() != nil && *sets.GetRemainingItemCount() != 0) {
		return false, fmt.Errorf("incomplete receiver inventory")
	}
	found := false
	for n := range sets.Items {
		o := &sets.Items[n]
		target, e := access.Target(o)
		if e != nil || target.Workload == nil || !ownedDeclaration(o, "AppCapabilitySet", b.pin) || caller && !callerNamespaces(o)[name] || !caller && target.Namespace != name {
			continue
		}
		guard := !caller && access.Standalone(o) && target.Workload.Kind == "Deployment" && target.Workload.Name == ns.Labels[constants.ApplicationNameLabel] && access.Published(o)
		if found && !guard {
			continue
		}
		live := CapabilitySet()
		if err := b.live.Get(ctx, client.ObjectKeyFromObject(o), live); err != nil {
			return false, err
		}
		if !sameDeclaration(o, live, b.pin) {
			return false, fmt.Errorf("receiver declaration changed")
		}
		found = true
		if guard {
			if err := b.guardApplication(ctx, ns, live, target); err != nil {
				return false, err
			}
		}
		if caller || ns.Labels[constants.ApplicationNameLabel] == "" {
			break
		}
	}
	return found, nil
}

// Enrollment changes only the proxy default and names its existing TCP port.
// The release keeps its account, Service, application ports and image. Grants
// can subsequently change without another rollout.
func (b receiverBindings) guardApplication(ctx context.Context, ns *core.Namespace, set *unstructured.Unstructured, t access.TargetSpec) error {
	r, e := access.PublishedReceiver(set)
	if e != nil {
		return nil
	}
	name := ns.Labels[constants.ApplicationNameLabel]
	owner := ns.Labels["bytetrade.io/ns-owner"]
	if ns.Name != t.Namespace || ns.Status.Phase != core.NamespaceActive || name == "" || owner == "" || ns.Labels[constants.ApplicationInstallUserLabel] != owner || name != t.Workload.Name || ns.UID != r.NamespaceUID || ns.DeletionTimestamp != nil ||
		ns.Annotations[access.Installation] != string(b.pin) || ns.Labels[access.Group+"/network-uid"] != string(ns.UID) {
		return nil
	}
	var d appsv1.Deployment
	if err := b.live.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: name}, &d); err != nil {
		return client.IgnoreNotFound(err)
	}
	tpl := &d.Spec.Template
	if d.UID != r.WorkloadUID || d.DeletionTimestamp != nil || !helmOwned(&d, name, ns.Name) || d.Spec.Selector == nil || len(d.Spec.Selector.MatchExpressions) != 0 ||
		!maps.Equal(d.Spec.Selector.MatchLabels, r.Selector) || !labels.SelectorFromSet(r.Selector).Matches(labels.Set(tpl.Labels)) || !canEnroll(ns, tpl) ||
		tpl.Spec.ServiceAccountName != t.Account && !(t.Account == "default" && tpl.Spec.ServiceAccountName == "") {
		return nil
	}
	before := d.DeepCopy()
	if tpl.Annotations == nil {
		tpl.Annotations = map[string]string{}
	}
	tpl.Annotations[inboundPolicy] = "deny"
	tpl.Annotations[access.GatewayEntry] = string(d.UID)
	c := &tpl.Spec.Containers[0]
	c.Ports = append(c.Ports, core.ContainerPort{Name: "mesh-api-in", Protocol: core.ProtocolTCP, ContainerPort: 4143})
	return b.Patch(ctx, &d, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

func canEnroll(ns *core.Namespace, t *core.PodTemplateSpec) bool {
	if t.Spec.HostNetwork || len(t.Spec.Containers) == 0 {
		return false
	}
	get := func(k string) string {
		if v, ok := t.Annotations[k]; ok {
			return v
		}
		return ns.Annotations[k]
	}
	if get(mesh.LinkerdInjectAnnotation) != mesh.LinkerdInjectEnabled || get("config.linkerd.io/skip-inbound-ports") != "" || get("config.linkerd.io/skip-subnets") != "" {
		return false
	}
	switch get(inboundPolicy) {
	case "all-authenticated", "cluster-authenticated":
	case "":
		// An app-service managed native proxy may have been installed without
		// an explicit policy. Stage the gateway route before switching to deny.
		if ns.Annotations[inboundPolicy] != "" ||
			t.Annotations[mesh.CallerLinkerdInjectManagedAnnotation] != mesh.CallerLinkerdInjectManagedValue ||
			t.Annotations[mesh.NativeSidecarAnnotation] != "true" || t.Annotations[mesh.LinkerdInjectAnnotation] != mesh.LinkerdInjectEnabled {
			return false
		}
	default:
		return false
	}
	for _, c := range slices.Concat(t.Spec.Containers, t.Spec.InitContainers) {
		for _, p := range c.Ports {
			if p.Name == "mesh-api-in" || p.ContainerPort == 4143 {
				return false
			}
		}
	}
	return true
}

func hasEntry(d *appsv1.Deployment) bool {
	t := &d.Spec.Template
	return d.UID != "" && d.DeletionTimestamp == nil && t.Annotations[access.GatewayEntry] == string(d.UID) && helmOwned(d, d.Name, d.Namespace) && access.GuardedReceiver(&t.ObjectMeta, &t.Spec)
}
