package projection

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	discovery "k8s.io/api/discovery/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kt "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func discover(ctx context.Context, r access.Registry, a access.Authority, uid types.UID, now time.Time) (Installation, error) {
	c, err := r.Catalog(ctx)
	if err != nil {
		return Installation{}, err
	}
	return discoverFrom(ctx, r, a, uid, now, c)
}

func indexedObject(name string, spec map[string]any) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	obj.SetNamespace(access.Namespace)
	obj.SetName(name)
	obj.SetUID(types.UID("uid-" + name))
	return obj
}

func receiverGraph(n int) (map[string]access.Fence, access.Catalog) {
	fences := map[string]access.Fence{}
	c := access.Catalog{Sets: map[string]*unstructured.Unstructured{}, Policies: map[string]*unstructured.Unstructured{}, Requests: map[string]*unstructured.Unstructured{}}
	for i := range n {
		dest, caller := fmt.Sprintf("service-%d", i), fmt.Sprintf("user-space-owner-%d", i)
		fences[dest] = access.Fence{UID: types.UID(dest), Mesh: true}
		fences[caller] = access.Fence{UID: types.UID(caller), Mesh: true}
		c.Sets[dest] = indexedObject(dest, object{"target": object{"namespace": dest, "service": "api", "serviceAccount": "backend"}})
		name := "grant-" + dest
		c.Policies[name] = indexedObject(name, object{"system": object{"targetRef": dest, "source": object{"namespace": caller, "application": "reader", "serviceAccount": "reader-sa"}}})
	}
	return fences, c
}

func metaEvent(ns, name string) *meta.PartialObjectMetadata {
	return &meta.PartialObjectMetadata{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns}}
}

func TestRouteByCallerAndReceiver(t *testing.T) {
	fences, cat := receiverGraph(256)
	c := &runtimeController{}
	refresh := meshKey("", access.Executor)
	caller := "user-space-owner-0"
	pod := metaEvent(caller, "pod")
	require.Equal(t, []reconcile.Request{refresh}, c.route("Pod", pod))
	cat.Requests["ticket"] = indexedObject("ticket", object{"source": object{"namespace": caller, "application": "desk", "serviceAccount": "desk-sa"}, "targetRef": "service-1"})
	cat.Policies["request-uid-ticket"] = indexedObject("request-uid-ticket", object{"requestRef": "ticket"})
	cat.Policies["shared"] = indexedObject("shared", object{"system": object{"targetRef": "service-2", "source": object{"namespaceType": "UserSpace", "application": "wizard", "serviceAccount": "wizard-sa"}}})
	c.index.Store(buildDependencies(fences, cat))
	keys := func(ns ...string) []reconcile.Request {
		var result []reconcile.Request
		for _, n := range ns {
			result = append(result, meshKey(n, access.Executor))
		}
		return result
	}
	for _, kind := range []string{"Pod", "StatefulSet", "ReplicaSet", "Deployment"} {
		require.ElementsMatch(t, keys("service-0", "service-1", "service-2"), c.route(kind, pod))
	}
	require.ElementsMatch(t, keys("service-0", "service-1", "service-2", caller), c.route("NetworkPolicy", pod))
	require.Empty(t, c.route("ServiceAccount", metaEvent(caller, "other")))
	require.Equal(t, keys("service-1"), c.route("ServiceAccount", metaEvent(caller, "desk-sa")))
	require.Equal(t, keys("service-2"), c.route("ServiceAccount", metaEvent("user-space-owner-255", "wizard-sa")))
	require.Equal(t, keys("service-0"), c.route("Application", metaEvent("", app.AppResourceName("reader", caller))))
	require.Equal(t, keys("service-0"), c.route("ServiceAccount", metaEvent("service-0", "backend")))
	require.Equal(t, keys("service-1"), c.route("Service", metaEvent("service-1", "api")))
	slice := metaEvent("service-1", "api-abc")
	require.Empty(t, c.route("EndpointSlice", slice))
	slice.Labels = map[string]string{discovery.LabelServiceName: "api"}
	require.Equal(t, keys("service-1"), c.route("EndpointSlice", slice))
	require.Equal(t, keys("service-1"), c.route("AuthorizationPolicy", slice))
	require.Equal(t, keys("service-1"), c.route("AppAccessRequest", cat.Requests["ticket"]))
	p := cat.Policies["request-uid-ticket"]
	require.Equal(t, keys("service-1"), c.route("AppAccessPolicy", p))
	require.Equal(t, keys("service-1"), c.route("AppCapabilitySet", cat.Sets["service-1"]))
	p.SetUID("replacement")
	require.Equal(t, keys("service-1", ""), c.route("AppAccessPolicy", p))
	require.Equal(t, keys(""), c.route("AppAccessPolicy", indexedObject("unknown", nil)))
	require.Len(t, c.index.Load().targets["service-1"].scope(fences), 3)
}

func TestReceiverRereadsOnlyContributingObjects(t *testing.T) {
	fences, cat := receiverGraph(256)
	cat.Requests["ticket"] = indexedObject("ticket", object{"targetRef": "service-1", "source": object{"namespace": "user-space-owner-0", "serviceAccount": "reader", "application": "reader"}})
	cat.Policies["request-uid-ticket"] = indexedObject("request-uid-ticket", object{"requestRef": "ticket"})
	target := buildDependencies(fences, cat).targets["service-1"]
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	inputs := map[string]map[string]*unstructured.Unstructured{"appcapabilitysets": cat.Sets, "appaccesspolicies": cat.Policies, "appaccessrequests": cat.Requests}
	dc.PrependReactor("*", "*", func(action kt.Action) (bool, runtime.Object, error) {
		require.Equal(t, "get", action.GetVerb())
		require.Equal(t, access.Namespace, action.GetNamespace())
		name := action.(kt.GetAction).GetName()
		obj := inputs[action.GetResource().Resource][name]
		require.NotNil(t, obj)
		return true, obj.DeepCopy(), nil
	})
	r := access.Registry{Dynamic: dc}
	live, err := target.read(t.Context(), r)
	require.NoError(t, err)
	require.Len(t, dc.Actions(), 4)
	require.Len(t, live.Sets, 1)
	require.Len(t, live.Policies, 2)
	set, req, source := live.Resolve(live.Policies["request-uid-ticket"])
	require.Equal(t, cat.Sets["service-1"], set)
	require.Equal(t, cat.Requests["ticket"], req)
	require.Equal(t, "reader", source["application"])
	cat.Requests["ticket"].SetUID("replacement")
	_, err = target.read(t.Context(), r)
	require.ErrorIs(t, err, errStaleBinding)
}

func TestFinalDeleteWakesCatalogWithoutPruning(t *testing.T) {
	h, _, _ := inventory(t)
	c, _ := nativeRuntime(t, h)
	c.dispatch = make(chan event.GenericEvent, 1)
	idx := buildDependencies(map[string]access.Fence{h.Name: {}}, access.Catalog{})
	idx.targets[h.Name].sets["gone"] = "pin"
	c.index.Store(idx)
	_, err := c.Reconcile(t.Context(), meshKey(h.Name, access.Executor))
	require.ErrorIs(t, err, errStaleBinding)
	require.Len(t, c.dispatch, 1)
	require.Empty(t, (<-c.dispatch).Object.GetNamespace())
	for _, action := range c.registry.Dynamic.(*dynamicfake.FakeDynamicClient).Actions() {
		require.Equal(t, "get", action.GetVerb())
	}
}

func TestRefreshFixedDeadlineAndIncompleteInventory(t *testing.T) {
	h, _, _ := inventory(t)
	c, _ := nativeRuntime(t, h)
	c.dispatch = make(chan event.GenericEvent, 6)
	a := access.Authority{Fences: map[string]access.Fence{"left": {}, "right": {}}}
	partial := false
	set := indexedObject("one", object{"target": object{"namespace": "left"}})
	dc := c.registry.Dynamic.(*dynamicfake.FakeDynamicClient)
	dc.PrependReactor("list", "appcapabilitysets", func(kt.Action) (bool, runtime.Object, error) {
		l := &unstructured.UnstructuredList{Items: []unstructured.Unstructured{*set.DeepCopy()}}
		l.SetResourceVersion("1")
		if partial {
			l.SetContinue("more")
		}
		return true, l, nil
	})
	run := func() {
		res, err := c.refresh(t.Context(), a)
		require.NoError(t, err)
		require.Positive(t, res.RequeueAfter)
	}
	run()
	require.Len(t, c.dispatch, 2)
	<-c.dispatch
	<-c.dispatch
	deadline := c.nextAudit
	run()
	require.Empty(t, c.dispatch)
	prior := c.index.Load()
	partial = true
	_, err := c.refresh(t.Context(), a)
	require.ErrorContains(t, err, "partial")
	require.Same(t, prior, c.index.Load())
	partial = false
	set.SetUID("another")
	run()
	require.Len(t, c.dispatch, 1)
	require.Equal(t, "left", (<-c.dispatch).Object.GetNamespace())
	require.Equal(t, deadline, c.nextAudit)
	c.nextAudit = time.Now().Add(-time.Second)
	run()
	require.Len(t, c.dispatch, 2)
}

func BenchmarkMeshRepair(b *testing.B) {
	const count = 256
	fences, cat := receiverGraph(count)
	c := &runtimeController{}
	c.index.Store(buildDependencies(fences, cat))
	pod := metaEvent("user-space-owner-0", "reader")
	plans := map[string][]Grant{}
	var all []reconcile.Request
	for i := range count {
		l := apiListener()
		l.Namespace = fmt.Sprintf("service-%d", i)
		all = append(all, meshKey(l.Namespace, access.Executor))
		for j := range 4 {
			plans[l.Namespace] = append(plans[l.Namespace], Grant{Listener: l, Namespace: fmt.Sprintf("user-space-owner-%d", i), Account: fmt.Sprintf("sa-%d", j), Match: access.HTTPMatch{Method: "GET", Path: "/shared"}})
		}
	}
	require.Len(b, c.route("Pod", pod), 1)
	for _, size := range []int{1, count} {
		b.Run(fmt.Sprintf("receivers-%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				keys := all
				if size == 1 {
					keys = c.route("Pod", pod)
				}
				for _, key := range keys {
					gs := plans[key.Namespace]
					got, err := Mesh([]Listener{gs[0].Listener}, gs)
					if err != nil || len(got) != 4 {
						b.Fatalf("projection failed %v", err)
					}
				}
			}
		})
	}
}
