package projection

import (
	"errors"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
)

func meshFixture(t *testing.T, uid types.UID) MeshHandoff {
	t.Helper()
	l := apiListener()
	a := Grant{Listener: l, Match: access.HTTPMatch{Method: "GET", Path: "/app-service/v1/systemenvs"}, Namespace: "user-space-alice", Account: "system-frontend"}
	b := a
	b.Namespace = "user-space-bob"
	h := MeshHandoff{Handoff: Handoff{Name: l.Namespace, UID: uid, Release: "release", Exclusive: true}, Listeners: []Listener{l}, Catalog: []Grant{a, b}}
	var err error
	h.Digest, err = h.CatalogDigest()
	require.NoError(t, err)
	return h
}

func TestMeshHandoff(t *testing.T) {
	h := meshFixture(t, "uid")
	k := fake.NewClientset(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: h.Name, UID: h.UID}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}})
	lists := map[schema.GroupVersionResource]string{}
	for kind, gvr := range meshResources {
		lists[gvr] = kind + "List"
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), lists)
	objects, err := Mesh(h.Listeners, h.Catalog)
	require.NoError(t, err)
	for i := range objects {
		o := &objects[i]
		o.SetUID("uid-" + types.UID(o.GetKind()))
		o.SetResourceVersion("42")
	}
	var readErr error
	var partial bool
	dc.PrependReactor("list", "*", func(a kt.Action) (bool, runtime.Object, error) {
		list := &unstructured.UnstructuredList{}
		list.SetAPIVersion(a.GetResource().GroupVersion().String())
		list.SetKind(lists[a.GetResource()])
		list.SetResourceVersion("1")
		for _, o := range objects {
			if meshResources[o.GetKind()] == a.GetResource() {
				list.Items = append(list.Items, *o.DeepCopy())
			}
		}
		if partial {
			list.SetContinue("more")
		}
		if readErr != nil {
			return true, nil, readErr
		}
		return true, list, nil
	})
	conflict := errors.New("conflict")
	dc.PrependReactor("delete", "*", func(a kt.Action) (bool, runtime.Object, error) {
		require.Equal(t, "authorizationpolicies", a.GetResource().Resource)
		pre := a.(kt.DeleteAction).GetDeleteOptions().Preconditions
		require.EqualValues(t, "uid-AuthorizationPolicy", *pre.UID)
		require.Equal(t, "42", *pre.ResourceVersion)
		return true, nil, conflict
	})
	run := func(h MeshHandoff, grants []Grant) error {
		stable, err := h.Reconcile(t.Context(), k, dc, grants)
		require.Equal(t, err == nil, stable)
		return err
	}
	require.NoError(t, run(h, h.Catalog))
	// A separately enrolled ingress route is never part of Linkerd's
	// object inventory, even though the resources share a GVR.
	ingress := objects[1].DeepCopy()
	ingress.SetName("sys-desktop")
	ingress.SetLabels(map[string]string{"gateway.olares.io/entry-registry": "srr"})
	controller := true
	ingress.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "gateway.olares.io/v1alpha1", Kind: "SharedRouteRegistry", Name: "sys-desktop", UID: "srr", Controller: &controller}})
	parent := object{"group": gatewayGroup, "kind": "Gateway", "name": "app-gateway", "namespace": "os-gateway", "sectionName": "l4-mtls"}
	ingress.Object["spec"] = object{"parentRefs": []any{parent}}
	objects = append(objects, *ingress)
	require.ErrorContains(t, run(h, h.Catalog), "unrecognized")
	enrolled := h
	enrolled.EntryRoutes = access.EntryRoutes{"sys-desktop": "srr"}
	require.Error(t, run(enrolled, h.Catalog))
	enrolled.Digest, err = enrolled.CatalogDigest()
	require.NoError(t, err)
	require.NoError(t, run(enrolled, h.Catalog))
	parent["kind"] = "Server"
	require.ErrorContains(t, run(enrolled, h.Catalog), "unrecognized")
	objects = objects[:len(objects)-1]
	for _, mutate := range []func(*MeshHandoff){
		func(h *MeshHandoff) { h.Exclusive = false }, func(h *MeshHandoff) { h.Digest = "changed" },
		func(h *MeshHandoff) { h.Name = "other" }, func(h *MeshHandoff) { h.UID = "replaced" },
	} {
		bad := h
		mutate(&bad)
		require.Error(t, run(bad, nil))
	}
	extra := h.Catalog[0]
	extra.Account = "other"
	require.Error(t, run(h, []Grant{extra}))
	partial = true
	require.ErrorContains(t, run(h, nil), "incomplete")
	partial = false
	readErr = errors.New("unavailable")
	require.ErrorIs(t, run(h, nil), readErr)
	readErr = nil
	objects[0].SetFinalizers([]string{"other"})
	require.ErrorContains(t, run(h, nil), "unstable")
	objects[0].SetFinalizers(nil)
	for _, a := range dc.Actions() {
		require.Equal(t, "list", a.GetVerb())
	}
	require.ErrorIs(t, run(h, nil), conflict)
	objects[1].Object["spec"] = object{}
	require.ErrorIs(t, run(h, h.Catalog), conflict)
}
