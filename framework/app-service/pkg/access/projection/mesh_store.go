package projection

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/telemetry"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// MeshHandoff covers one exclusively fenced namespace. Catalog includes
// retired routes until their removal is confirmed. Never derive it from a
// label or from the resources being reconciled.
type MeshHandoff struct {
	EntryRoutes access.EntryRoutes
	Handoff
	Listeners    []Listener
	Catalog      []Grant
	Routes       []string
	withdrawOnly bool
}

var meshResources = map[string]schema.GroupVersionResource{
	"Server":                {Group: policyGroup, Version: "v1beta3", Resource: "servers"},
	"HTTPRoute":             {Group: gatewayGroup, Version: "v1", Resource: "httproutes"},
	"MeshTLSAuthentication": {Group: policyGroup, Version: "v1alpha1", Resource: "meshtlsauthentications"},
	"AuthorizationPolicy":   {Group: policyGroup, Version: "v1alpha1", Resource: "authorizationpolicies"},
	"ServerAuthorization":   {Group: policyGroup, Version: "v1beta1", Resource: "serverauthorizations"},
	"GRPCRoute":             {Group: gatewayGroup, Version: "v1", Resource: "grpcroutes"},
}

func (h MeshHandoff) CatalogDigest() (string, error) {
	objects, err := Mesh(h.Listeners, h.Catalog)
	if err != nil {
		return "", err
	}
	return h.digest(objects), nil
}

func (h MeshHandoff) digest(objects []unstructured.Unstructured) string {
	if len(h.Routes) > 0 {
		return objectName("mesh", []any{objects, h.EntryRoutes, h.Routes})
	}
	if len(h.EntryRoutes) > 0 {
		return objectName("mesh", []any{objects, h.EntryRoutes})
	}
	return objectName("mesh", objects)
}

type meshObjects map[string]*unstructured.Unstructured

func indexMesh(items []unstructured.Unstructured) meshObjects {
	result := meshObjects{}
	for i := range items {
		o := &items[i]
		result[o.GetKind()+"/"+o.GetName()] = o
	}
	return result
}

// Withdrawal must survive deletion of the caller namespace. A tenant
// annotation can only derive a deletion key from an enrolled base route.
// It never adds an active grant to the reviewed catalog.
func (h MeshHandoff) retired(o *unstructured.Unstructured) bool {
	if slices.Contains(h.Routes, o.GetName()) {
		return true
	}
	tenant := o.GetAnnotations()[tenantAnnotation]
	return tenant != "" && len(validation.IsDNS1123Label(tenant)) == 0 && slices.ContainsFunc(h.Routes, func(base string) bool {
		return tenantRoute(base, tenant) == o.GetName()
	})
}

func (h MeshHandoff) inventory(ctx context.Context, dc dynamic.Interface, catalog meshObjects) (meshObjects, error) {
	live := meshObjects{}
	var blocked error
	for _, kind := range slices.Sorted(maps.Keys(meshResources)) {
		gvr := meshResources[kind]
		list, err := dc.Resource(gvr).Namespace(h.Name).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		if list == nil || list.GetContinue() != "" || list.GetResourceVersion() == "" {
			return nil, fmt.Errorf("incomplete %s inventory", kind)
		}
		for i := range list.Items {
			o := &list.Items[i]
			key := kind + "/" + o.GetName()
			if kind == "HTTPRoute" && catalog[key] == nil && o.GetNamespace() == h.Name && h.EntryRoutes.Owns(o) {
				continue
			}
			retired := catalog[key] == nil && (kind == "HTTPRoute" || kind == "MeshTLSAuthentication" || kind == "AuthorizationPolicy") && h.retired(o)
			if catalog[key] == nil && !retired {
				// Drift blocks publication, but finish all reads for independent revocations.
				blocked = fmt.Errorf("unrecognized or unstable %s in handed-over namespace", kind)
				continue
			}
			if live[key] != nil || o.GetNamespace() != h.Name || o.GetKind() != kind || o.GetAPIVersion() != gvr.GroupVersion().String() ||
				o.GetUID() == "" || o.GetResourceVersion() == "" || o.GetDeletionTimestamp() != nil || len(o.GetOwnerReferences()) != 0 || len(o.GetFinalizers()) != 0 {
				return nil, fmt.Errorf("unrecognized or unstable %s in handed-over namespace", kind)
			}
			live[key] = o
		}
	}
	return live, blocked
}

// With an incomplete trust boundary, never create, update or prune dependencies.
// Only detach an exact, previously reviewed binding that lost a caller. A shared
// route must be detached as a unit until its identity set can safely be rebuilt.
func (h MeshHandoff) withdraw(ctx context.Context, dc dynamic.Interface, catalog, live, want meshObjects) error {
	api := dc.Resource(meshResources["AuthorizationPolicy"]).Namespace(h.Name)
	removed := 0
	for _, key := range slices.Sorted(maps.Keys(live)) {
		o := live[key]
		if o.GetKind() != "AuthorizationPolicy" {
			continue
		}
		name := o.GetName()
		ref := "MeshTLSAuthentication/" + name
		if want[key] != nil && !lostCaller(live[ref], want[ref]) {
			continue
		}
		if reviewed := catalog[key]; reviewed != nil && reviewed.GetAnnotations()[tenantAnnotation] != o.GetAnnotations()[tenantAnnotation] {
			continue
		}
		expected := authorization(h.Name, name)
		if !reflect.DeepEqual(o.Object["spec"], expected.Object["spec"]) {
			continue
		}
		// The scoped role has list but no get. Recheck only this binding, including
		// its UID, before the conditional delete. A replacement must be reviewed.
		list, err := api.List(ctx, metav1.ListOptions{FieldSelector: "metadata.name=" + name})
		if err != nil {
			return err
		}
		if list == nil || list.GetContinue() != "" || list.GetResourceVersion() == "" || len(list.Items) != 1 {
			return fmt.Errorf("incomplete authorization readback")
		}
		current := &list.Items[0]
		uid, rv := o.GetUID(), o.GetResourceVersion()
		if current.GetName() != name || current.GetNamespace() != h.Name || current.GetUID() != uid || current.GetResourceVersion() != rv {
			return fmt.Errorf("authorization changed during withdrawal")
		}
		err = api.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
		telemetry.Write("AuthorizationPolicy", "delete", err)
		if err != nil {
			return err
		}
		removed++
		if removed >= maxLayerWrites {
			break
		}
	}
	return nil
}

func lostCaller(live, want *unstructured.Unstructured) bool {
	if live == nil || want == nil {
		return false
	}
	identities := func(o *unstructured.Unstructured) (map[string]bool, bool) {
		refs, ok, err := unstructured.NestedSlice(o.Object, "spec", "identityRefs")
		if !ok || err != nil || len(refs) == 0 {
			return nil, false
		}
		ids := make(map[string]bool, len(refs))
		for _, ref := range refs {
			id, ok := ref.(object)
			ns, _ := id["namespace"].(string)
			name, _ := id["name"].(string)
			if !ok || id["kind"] != "ServiceAccount" || name == "" || ns == "" {
				return nil, false
			}
			ids[ns+"/"+name] = true
		}
		return ids, true
	}
	old, ok := identities(live)
	if !ok {
		return false
	}
	next, ok := identities(want)
	if !ok {
		return false
	}
	for id := range old {
		if !next[id] {
			return true
		}
	}
	return false
}

const maxLayerWrites = 32

// Each pass changes one dependency layer. Independent writes are bounded
// and all parents are read back before any authorization is attached.
// Never remove a deny listener. Detach stale grants before changing a
// route or repairing its parent. A pure identity change is one atomic
// replacement so that another tenant's grant stays in effect.
func (h MeshHandoff) Reconcile(ctx context.Context, k kubernetes.Interface, dc dynamic.Interface, active []Grant) (bool, error) {
	return h.reconcile(ctx, k, dc, active, nil)
}

func (h MeshHandoff) reconcile(ctx context.Context, k kubernetes.Interface, dc dynamic.Interface, active []Grant, ready map[string]bool) (bool, error) {
	catalog, err := Mesh(h.Listeners, h.Catalog)
	if err != nil || len(h.Listeners) == 0 || h.UID == "" || h.Release == "" || !h.Exclusive || h.Digest != h.digest(catalog) {
		return false, fmt.Errorf("invalid mesh handoff")
	}
	for _, l := range h.Listeners {
		if l.Namespace != h.Name {
			return false, fmt.Errorf("listener outside handoff")
		}
	}
	approved := map[string]bool{}
	for _, g := range h.Catalog {
		approved[objectName("grant", g.canonical())] = true
	}
	parents := map[string]string{}
	for _, g := range active {
		parents[g.routeName()] = g.Listener.name()
		if !approved[objectName("grant", g.canonical())] {
			return false, fmt.Errorf("grant outside reviewed catalog")
		}
	}
	items, err := Mesh(h.Listeners, active)
	if err != nil {
		return false, err
	}
	ns := namespaceStore{client: k, name: h.Name}
	if err = h.verify(ctx, ns); err != nil {
		return false, err
	}
	reviewed := indexMesh(catalog)
	live, blocked := h.inventory(ctx, dc, reviewed)
	if live == nil {
		return false, blocked
	}
	if err = h.verify(ctx, ns); err != nil {
		return false, err
	}
	want := indexMesh(items)
	if blocked != nil || h.withdrawOnly {
		if err := h.withdraw(ctx, dc, reviewed, live, want); err != nil {
			return false, err
		}
		if blocked != nil {
			return false, blocked
		}
		return false, access.ErrGuardDrift
	}
	same := func(key string) bool {
		return live[key] != nil && want[key] != nil && live[key].GetAnnotations()[tenantAnnotation] == want[key].GetAnnotations()[tenantAnnotation] && reflect.DeepEqual(live[key].Object["spec"], want[key].Object["spec"])
	}
	// Drain obsolete authorizations before dependencies. Keep a barrier
	// between layers and share the readback across all revoked identities.
	for _, kind := range []string{"AuthorizationPolicy", "MeshTLSAuthentication", "HTTPRoute"} {
		removed := 0
		for _, key := range slices.Sorted(maps.Keys(live)) {
			o := live[key]
			if o.GetKind() != kind {
				continue
			}
			remove := want[key] == nil
			if kind == "AuthorizationPolicy" && !remove {
				name := o.GetName()
				parent := parents[name]
				remove = !same(key) || !same("HTTPRoute/"+name) || !same("Server/"+parent) || live["MeshTLSAuthentication/"+name] == nil
			}
			if remove {
				uid, rv := o.GetUID(), o.GetResourceVersion()
				err = dc.Resource(meshResources[kind]).Namespace(h.Name).Delete(ctx, o.GetName(), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
				telemetry.Write(kind, "delete", err)
				removed++
				if err != nil || removed >= maxLayerWrites {
					return false, err
				}
			}
		}
		if removed > 0 {
			return false, nil
		}
	}
	// Only pipeline additions. Drift and identity replacements retain the
	// original repair order and cannot publish partial progress.
	additive := len(live) < len(want)
	if additive {
		for key := range live {
			if !same(key) {
				additive = false
				break
			}
		}
	}
	order := []string{"Server", "MeshTLSAuthentication", "HTTPRoute", "AuthorizationPolicy"}
	if additive {
		// Finish each bounded batch before starting unrelated routes. All
		// dependencies must have been read back, never just written.
		order = []string{"Server", "AuthorizationPolicy", "HTTPRoute", "MeshTLSAuthentication"}
		if ready != nil {
			for name := range parents {
				if live["AuthorizationPolicy/"+name] != nil {
					ready[name] = true
				}
			}
		}
	}
	keys := slices.Sorted(maps.Keys(want))
	for _, kind := range order {
		written := 0
		for _, key := range keys {
			o := want[key]
			if o.GetKind() != kind || same(key) {
				continue
			}
			if additive && kind != "Server" {
				name := o.GetName()
				if live["Server/"+parents[name]] == nil ||
					(kind != "MeshTLSAuthentication" && live["MeshTLSAuthentication/"+name] == nil) ||
					(kind == "AuthorizationPolicy" && live["HTTPRoute/"+name] == nil) {
					continue
				}
			}
			resource := dc.Resource(meshResources[kind]).Namespace(h.Name)
			if live[key] == nil {
				_, err = resource.Create(ctx, o, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
				telemetry.Write(kind, "create", err)
				written++
				if err != nil || written >= maxLayerWrites {
					return false, err
				}
				continue
			}
			current := live[key]
			a := current.GetAnnotations()
			if tenant := o.GetAnnotations()[tenantAnnotation]; tenant != "" {
				if a == nil {
					a = map[string]string{}
				}
				a[tenantAnnotation] = tenant
			} else {
				delete(a, tenantAnnotation)
			}
			current.SetAnnotations(a)
			current.Object["spec"] = o.Object["spec"]
			_, err = resource.Update(ctx, current, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
			telemetry.Write(kind, "update", err)
			written++
			if err != nil || written >= maxLayerWrites {
				return false, err
			}
		}
		if written > 0 {
			return false, nil
		}
	}
	return true, nil
}
