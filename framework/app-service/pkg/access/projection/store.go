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
		if err != nil {
			return nil, err
		}
		if list.GetResourceVersion() == "" || list.GetContinue() != "" || list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() != 0 {
			return nil, fmt.Errorf("incomplete mesh inventory")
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

// The compiler emits sorted, unique ServiceAccount references. Only a strict
// superset on the same tenant may retain a live grant. Unknown fields, name
// changes and removals all take the revoke-first path.
func addsIdentities(old, next *unstructured.Unstructured) bool {
	if old == nil || next == nil || old.GetDeletionTimestamp() != nil ||
		old.GetAnnotations()[tenantAnnotation] != next.GetAnnotations()[tenantAnnotation] {
		return false
	}
	before, _ := old.Object["spec"].(object)
	after, _ := next.Object["spec"].(object)
	refs, _ := before["identityRefs"].([]any)
	want, _ := after["identityRefs"].([]any)
	if len(before) != 1 || len(after) != 1 || len(refs) == 0 || len(refs) >= len(want) {
		return false
	}
	for _, ref := range want {
		if reflect.DeepEqual(refs[0], ref) {
			refs = refs[1:]
			if len(refs) == 0 {
				return true
			}
		}
	}
	return false
}

func unchangedListener(route *unstructured.Unstructured, live, want meshObjects) bool {
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(parents) != 1 {
		return false
	}
	parent, _ := parents[0].(object)
	name, _ := parent["name"].(string)
	key := "Server/" + name
	return parent["kind"] == "Server" && parent["group"] == policyGroup && sameMesh(live[key], want[key])
}

// Apply never writes NetworkPolicies. Read back each layer before granting
// access. Revoke first unless adding callers to an unchanged route and server.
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
	growth := map[string]bool{}
	liveKeys := slices.Sorted(maps.Keys(live))
	for _, kind := range []string{"AuthorizationPolicy", "HTTPRoute", "MeshTLSAuthentication", "NetworkAuthentication"} {
		removed := 0
		for _, key := range liveKeys {
			o := live[key]
			if o.GetKind() != kind {
				continue
			}
			stable := sameMesh(o, want[key]) || growth[key]
			if kind == "AuthorizationPolicy" {
				// Kubelet and mTLS grants may target the same exact HTTPRoute.
				route := "HTTPRoute/" + value(o, "spec", "targetRef", "name")
				auth := "MeshTLSAuthentication/" + o.GetName()
				if want["NetworkAuthentication/"+o.GetName()] != nil {
					auth = "NetworkAuthentication/" + o.GetName()
				}
				stable = stable && sameMesh(live[route], want[route])
				if stable && auth == "MeshTLSAuthentication/"+o.GetName() && route == "HTTPRoute/"+o.GetName() && addsIdentities(live[auth], want[auth]) {
					growth[auth] = unchangedListener(want[route], live, want)
				}
				stable = stable && (growth[auth] || sameMesh(live[auth], want[auth]))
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
		if removed > 0 {
			return false, nil
		}
	}
	// Authentication and route resources are independent. Never install the
	// allow rule until both have been read back in a fresh reconciliation.
	type layer struct{ dependencies, grants []*unstructured.Unstructured }
	var listeners []*unstructured.Unstructured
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
			listeners = append(listeners, o)
		case "AuthorizationPolicy":
			next.grants = append(next.grants, o)
		default:
			next.dependencies = append(next.dependencies, o)
		}
	}
	for _, batch := range [][]*unstructured.Unstructured{listeners, startup.dependencies, startup.grants, ordinary.dependencies, ordinary.grants} {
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
				canUpdate := kind == "Server" || kind == "MeshTLSAuthentication" && addsIdentities(curr, o)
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
