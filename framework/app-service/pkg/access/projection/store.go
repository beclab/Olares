package projection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

const (
	namespaceKey = access.Group + "/mesh-namespace"
	ownerLabel   = access.Group + "/mesh-executor"
	// Per namespace and pass. The shared Mesh client also limits API requests.
	maxRemovals   = 64
	maxCreates    = 128
	createWorkers = 4
)

var resources = map[string]schema.GroupVersionResource{
	"NetworkAuthentication": {Group: policyGroup, Version: "v1alpha1", Resource: "networkauthentications"},
	"Server":                {Group: policyGroup, Version: "v1beta3", Resource: "servers"},
	"HTTPRoute":             {Group: gatewayGroup, Version: "v1", Resource: "httproutes"},
	"MeshTLSAuthentication": {Group: policyGroup, Version: "v1alpha1", Resource: "meshtlsauthentications"},
	"AuthorizationPolicy":   {Group: policyGroup, Version: "v1alpha1", Resource: "authorizationpolicies"},
}

type Store struct {
	Client            dynamic.Interface
	Namespace         string
	UID, Installation types.UID
	// Check is a live read of namespace, executor and enrollment, also
	// performed on read-only passes before reporting convergence.
	Check    func(context.Context) error
	Restore  func() error
	takeover bool
	startup  map[string]bool
	// Inspect the verified inventory before any grants can be withdrawn.
	observe func(live, want meshObjects)
}

func (s Store) api(kind string) dynamic.ResourceInterface {
	return s.Client.Resource(resources[kind]).Namespace(s.Namespace)
}

func (s Store) bind(o *unstructured.Unstructured) {
	labels := o.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[ownerLabel] = access.Executor
	o.SetLabels(labels)
	annotations := o.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[access.Installation] = string(s.Installation)
	annotations[namespaceKey] = string(s.UID)
	o.SetAnnotations(annotations)
}

func (s Store) inventory(ctx context.Context) (meshObjects, error) {
	live := meshObjects{}
	for _, kind := range slices.Sorted(maps.Keys(resources)) {
		list, err := s.api(kind).List(ctx, meta.ListOptions{LabelSelector: ownerLabel + "=" + access.Executor})
		if err != nil || !access.CompleteList(list) {
			return nil, access.InventoryError("mesh inventory", err)
		}
		for i := range list.Items {
			o := &list.Items[i]
			if s.takeover && !s.keep(o, "") {
				continue
			}
			if o.GetNamespace() != s.Namespace || o.GetKind() != kind || o.GetAPIVersion() != resources[kind].GroupVersion().String() ||
				o.GetUID() == "" || o.GetResourceVersion() == "" || len(o.GetOwnerReferences()) != 0 || len(o.GetFinalizers()) != 0 ||
				o.GetLabels()[ownerLabel] != access.Executor || o.GetAnnotations()[namespaceKey] != string(s.UID) || o.GetAnnotations()[access.Installation] != string(s.Installation) {
				return nil, fmt.Errorf("foreign or unversioned mesh object")
			}
			live[kind+"/"+o.GetName()] = o
		}
	}
	return live, nil
}

func sameMesh(a, b *unstructured.Unstructured) bool {
	return a != nil && b != nil && a.GetDeletionTimestamp() == nil && a.GetAnnotations()[tenantAnnotation] == b.GetAnnotations()[tenantAnnotation] && reflect.DeepEqual(a.Object["spec"], b.Object["spec"])
}

// Keep a shared grant attached while its callers change. A mixed change
// removes departing identities first, then adds new ones after readback.
// Disjoint sets, tenant changes and other authentication forms revoke first.
func identityStep(old, next *unstructured.Unstructured) *unstructured.Unstructured {
	if old == nil || next == nil || old.GetDeletionTimestamp() != nil ||
		old.GetAnnotations()[tenantAnnotation] != next.GetAnnotations()[tenantAnnotation] {
		return nil
	}
	before, _ := old.Object["spec"].(object)
	after, _ := next.Object["spec"].(object)
	refs, _ := before["identityRefs"].([]any)
	want, _ := after["identityRefs"].([]any)
	if len(before) != 1 || len(after) != 1 || len(refs) == 0 || len(want) == 0 {
		return nil
	}
	// The compiler emits exact, namespace-qualified ServiceAccount refs.
	current := make(map[types.NamespacedName]bool, len(refs))
	key := func(raw any) types.NamespacedName {
		ref, _ := raw.(object)
		ns, _ := ref["namespace"].(string)
		name, _ := ref["name"].(string)
		if len(ref) != 3 || ref["kind"] != "ServiceAccount" || ns == "" || name == "" {
			return types.NamespacedName{}
		}
		return types.NamespacedName{Namespace: ns, Name: name}
	}
	for _, ref := range refs {
		id := key(ref)
		if id.Name == "" || current[id] {
			return nil
		}
		current[id] = true
	}
	var keep []any
	for _, ref := range want {
		id := key(ref)
		retain, seen := current[id]
		if id.Name == "" || seen && !retain {
			return nil
		}
		if retain {
			keep = append(keep, ref)
		}
		current[id] = false
	}
	if len(keep) == 0 {
		return nil
	}
	if len(keep) == len(refs) {
		return next
	}
	reduced := next.DeepCopy()
	reduced.Object["spec"] = object{"identityRefs": keep}
	return reduced
}

// Updating a shared authenticator is safe only while the same policy,
// listener and route stay in place. Per-instance IP grants are excluded.
func sharedTarget(name, target string, live, want meshObjects) bool {
	route := want[target]
	if route.GetKind() == "Server" {
		return name == "entry-"+route.GetName() && route.GetAnnotations()[entryServer] == "true" &&
			live[target] != nil && live[target].GetAnnotations()[entryServer] == "true"
	}
	if target != "HTTPRoute/"+name {
		return false
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(parents) != 1 {
		return false
	}
	parent, _ := parents[0].(object)
	server, _ := parent["name"].(string)
	key := "Server/" + server
	return parent["kind"] == "Server" && parent["group"] == policyGroup && sameMesh(live[key], want[key])
}

// Apply never writes NetworkPolicies. Read back each layer before granting
// access. Only an unchanged listener can retain a shared identity grant.
func (s Store) Apply(ctx context.Context, objects []unstructured.Unstructured) (bool, error) {
	if s.Namespace == "" || s.UID == "" || s.Installation == "" || s.Check == nil {
		return false, errors.New("missing mesh enrollment")
	}
	if err := s.Check(ctx); err != nil {
		return false, err
	}
	want := indexMesh(objects)
	if len(want) != len(objects) {
		return false, errors.New("duplicate mesh object")
	}
	for _, o := range want {
		gvr, known := resources[o.GetKind()]
		if !known || o.GetNamespace() != s.Namespace || o.GetName() == "" || o.GetAPIVersion() != gvr.GroupVersion().String() {
			return false, errors.New("invalid mesh scope")
		}
	}
	live, err := s.inventory(ctx)
	if err != nil {
		return false, err
	}
	if err = s.Check(ctx); err != nil {
		return false, err
	}
	if s.observe != nil {
		s.observe(live, want)
	}
	// Servers survive loss of every caller. A retired listener requires a
	// separate workload retirement, never a transient grant reconciliation.
	inPlace := map[string]bool{}
	var reductions []*unstructured.Unstructured
	liveKeys := slices.Sorted(maps.Keys(live))
	for _, kind := range []string{"AuthorizationPolicy", "HTTPRoute", "MeshTLSAuthentication", "NetworkAuthentication"} {
		removed := 0
		for _, key := range liveKeys {
			o := live[key]
			if o.GetKind() != kind {
				continue
			}
			stable := sameMesh(o, want[key]) || inPlace[key]
			if kind == "AuthorizationPolicy" {
				// Kubelet and mTLS grants may target the same exact HTTPRoute.
				route := value(o, "spec", "targetRef", "kind") + "/" + value(o, "spec", "targetRef", "name")
				auth := "MeshTLSAuthentication/" + o.GetName()
				if network := "NetworkAuthentication/" + o.GetName(); want[network] != nil {
					if want[auth] != nil {
						stable = stable && sameMesh(live[auth], want[auth])
					}
					auth = network
				}
				// Existing entry identities are staged before attaching a new
				// entry Server, so the original entrance never lacks a grant.
				staged := live[route] == nil && want[route] != nil && want[route].GetAnnotations()[entryServer] == "true"
				stable = stable && (staged || sameMesh(live[route], want[route]))
				if stable && !sameMesh(live[auth], want[auth]) {
					stable = false
					if auth == "MeshTLSAuthentication/"+o.GetName() && sharedTarget(o.GetName(), route, live, want) {
						step := identityStep(live[auth], want[auth])
						stable = step != nil
						inPlace[auth] = stable
						if stable && step != want[auth] {
							reductions = append(reductions, step)
						}
					}
				}
			}
			if stable {
				continue
			}
			if o.GetDeletionTimestamp() != nil {
				return false, nil
			}
			uid, rv := o.GetUID(), o.GetResourceVersion()
			if err = s.api(kind).Delete(ctx, o.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
				return false, err
			}
			removed++
			if removed >= maxRemovals {
				return false, nil
			}
		}
		if kind == "AuthorizationPolicy" && len(reductions) > 0 {
			return false, s.writeLayer(ctx, live, reductions[:min(len(reductions), maxRemovals)], createWorkers)
		}
		if removed > 0 {
			return false, nil
		}
	}
	// Linkerd disallows identical selectors on a replacement Server. Retire
	// only a managed entry whose exact deny rule is being replaced, after
	// every grant to the old workload has gone.
	for _, key := range liveKeys {
		old := live[key]
		if old.GetKind() != "Server" || old.GetAnnotations()[entryServer] != "true" || want[key] != nil {
			continue
		}
		for target, next := range want {
			if next.GetKind() != "Server" {
				continue
			}
			replacement := next.GetAnnotations()[entryServer] == "true" && sameMesh(old, next)
			if replacement || retiredFilesEntry(old, next) && sameMesh(live[target], next) {
				uid, rv := old.GetUID(), old.GetResourceVersion()
				return false, s.api("Server").Delete(ctx, old.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
			}
		}
	}
	// Authentication and route resources are independent. Never install the
	// allow rule until both have been read back in a fresh reconciliation.
	type layer struct{ dependencies, grants []*unstructured.Unstructured }
	var listeners, entries []*unstructured.Unstructured
	var startup, ordinary layer
	// Keep batch membership deterministic when a layer exceeds the limit.
	for _, key := range slices.Backward(slices.Sorted(maps.Keys(want))) {
		o := want[key]
		if sameMesh(live[key], o) {
			continue
		}
		next := &ordinary
		if s.startup[o.GetName()] {
			next = &startup
		}
		switch o.GetKind() {
		case "Server":
			if o.GetAnnotations()[entryServer] == "true" && live[key] == nil {
				entries = append(entries, o)
			} else {
				listeners = append(listeners, o)
			}
		case "AuthorizationPolicy":
			next.grants = append(next.grants, o)
		default:
			next.dependencies = append(next.dependencies, o)
		}
	}
	for _, batch := range [][]*unstructured.Unstructured{listeners, startup.dependencies, startup.grants, ordinary.dependencies, ordinary.grants, entries} {
		if len(batch) == 0 {
			continue
		}
		workers := createWorkers
		if batch[0].GetKind() == "Server" {
			workers = 1 // Keep listener changes serial.
		}
		return false, s.writeLayer(ctx, live, batch[:min(len(batch), maxCreates)], workers)
	}
	return true, nil
}

// A layer contains independent keys. Drain every in-flight request before
// retrying from fresh inventory, including after cancellation or a partial write.
func (s Store) writeLayer(ctx context.Context, live meshObjects, batch []*unstructured.Unstructured, workers int) error {
	group, work := errgroup.WithContext(ctx)
	group.SetLimit(workers)
	collisions := make([]*unstructured.Unstructured, len(batch))
	for i, o := range batch {
		if work.Err() != nil {
			break
		}
		group.Go(func() error {
			if err := work.Err(); err != nil {
				return err
			}
			kind := o.GetKind()
			if curr := live[kind+"/"+o.GetName()]; curr != nil {
				canUpdate := kind == "Server" || kind == "MeshTLSAuthentication" && sameMesh(identityStep(curr, o), o)
				if !canUpdate || curr.GetDeletionTimestamp() != nil {
					return errors.New("unstable mesh dependency")
				}
				curr.Object["spec"] = o.Object["spec"]
				_, err := s.api(kind).Update(work, curr, meta.UpdateOptions{FieldValidation: meta.FieldValidationStrict})
				return err
			}
			next := o.DeepCopy()
			s.bind(next)
			_, err := s.api(kind).Create(work, next, meta.CreateOptions{FieldValidation: meta.FieldValidationStrict})
			if s.takeover && apierrors.IsAlreadyExists(err) {
				collisions[i] = next
				return nil
			}
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	// Serialize legacy replacement with live identity and UID/version checks.
	for _, next := range collisions {
		if next != nil {
			if err := s.replaceLegacy(ctx, next); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}
