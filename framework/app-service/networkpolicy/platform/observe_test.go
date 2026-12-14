package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	ktest "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestBoundedHTTPDiagnostics(t *testing.T) {
	var rows []any
	for i := 0; i < 512; i++ {
		rows = append(rows, document{"id": fmt.Sprint(i), "meshAccepted": i != 511, "transportReady": i < 510})
	}
	sample, counts := summarizeHTTP(rows, 17, "fixture")
	if len(sample) != maxHTTPDetails || counts["truncated"] != true || counts["total"] != int64(512) || counts["meshAccepted"] != int64(511) || counts["transportReady"] != int64(510) || counts["generation"] != int64(17) || counts["digest"] != "fixture" {
		t.Fatalf("incomplete diagnostic counts: %v", counts)
	}
	if sample[0].(document)["id"] != "510" || sample[1].(document)["id"] != "511" {
		t.Fatal("failed rows were hidden")
	}
	for _, row := range rows {
		row.(document)["meshAccepted"] = false
	}
	sample, counts = summarizeHTTP(rows, 18, "another")
	if len(sample) != maxHTTPDetails || counts["transportReady"] != int64(0) {
		t.Fatal("failed diagnostics escaped budget")
	}
}

// Simulate only API persistence. No proxy or dataplane is present: the
// observation must report zero accepted operations after a successful load.
func TestVersionedObservationAndLoss(t *testing.T) {
	t.Setenv(RequiredEnv, "true")
	ctx := t.Context()
	baseline, err := compileBusiness(t, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer baseline.Activate()
	files, err := Delivery()
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"app.kubernetes.io/managed-by": controller}
	pins := map[string]types.UID{}
	var resources []runtime.Object
	for id, raw := range files {
		pins[id] = types.UID("seed-" + id)
		resources = append(resources, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: SeedPrefix + id, Namespace: "kube-system", UID: pins[id], Labels: labels}, Immutable: ptr.To(true), Data: map[string]string{SeedKey: raw}})
	}
	raw, err := json.Marshal(pins)
	if err != nil {
		t.Fatal(err)
	}
	record := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{UID: "installation", Namespace: "kube-system", Name: controller, Labels: labels, Annotations: map[string]string{Pins: string(raw), ReleaseDigest: DeliveryDigest(files), marker: "pending"}}}
	kube := kubefake.NewSimpleClientset(append(resources, record)...)
	kinds := map[schema.GroupVersionResource]string{}
	for _, kind := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		gvr, err := frameworkmesh.Resource(kind)
		if err != nil {
			t.Fatal(err)
		}
		kinds[gvr] = kind + "List"
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds)
	dc.PrependReactor("create", "*", func(a ktest.Action) (bool, runtime.Object, error) {
		o := a.(ktest.CreateAction).GetObject().(*unstructured.Unstructured)
		o.SetUID(types.UID("live-" + o.GetName()))
		o.SetResourceVersion("1")
		o.SetGeneration(1)
		return false, nil, nil
	})
	store, err := Open(ctx, kube, dc)
	if err != nil {
		t.Fatal(err)
	}
	api := dc.Resource(Resource)
	read := func() *unstructured.Unstructured {
		root, err := api.Get(ctx, Name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	current := read()
	if _, err := CompiledEpoch(current); err != nil {
		t.Fatal(err)
	}
	// Exercise the CLI reader over its JSON transport with the same API
	// identities. A changed receipt cannot fall through to the old reader.
	prefix := "/apis/" + Resource.GroupVersion().String() + "/"
	view := current.DeepCopy()
	config := &rest.Config{Host: "https://fixture.invalid", QPS: 100, Burst: 100, Transport: policyTransport(func(req *http.Request) (*http.Response, error) {
		var value any
		var e error
		switch p := req.URL.Path; {
		case p == prefix+Resource.Resource+"/"+Name:
			value = view
		case p == "/api/v1/namespaces/kube-system/configmaps/"+controller:
			value, e = kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controller, meta.GetOptions{})
		case strings.HasPrefix(p, prefix+ServiceResource.Resource+"/"):
			value, e = dc.Resource(ServiceResource).Get(ctx, strings.TrimPrefix(p, prefix+ServiceResource.Resource+"/"), meta.GetOptions{})
		default:
			return nil, fmt.Errorf("unexpected API read %q", p)
		}
		if e != nil {
			return nil, e
		}
		data, e := json.Marshal(value)
		if e != nil {
			return nil, e
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	if err = Read(ctx, config); err != nil {
		t.Fatal(err)
	}
	view.Object["status"].(document)["loadedDigest"] = "stale"
	if err = Read(ctx, config); err == nil {
		t.Fatal("reader accepted a stale digest")
	}
	view, err = Seed()
	if err != nil {
		t.Fatal(err)
	}
	if err = Read(ctx, config); err == nil || !strings.Contains(err.Error(), "single policy disabled") {
		t.Fatalf("legacy reader in bundle mode: %v", err)
	}
	if err = store.observe(ctx, current); err != nil {
		t.Fatal(err)
	}
	root := read()
	summary, ok, err := unstructured.NestedMap(root.Object, "status", "httpSummary")
	if err != nil || !ok || summary["digest"] != store.digest || summary["total"] == int64(0) || summary["meshAccepted"] != int64(0) || summary["transportReady"] != int64(0) {
		t.Fatalf("unexpected empty dataplane observation: %v %v", summary, err)
	}
	dc.ClearActions()
	if err = store.observe(ctx, root); err != nil {
		t.Fatal(err)
	}
	for _, a := range dc.Actions() {
		if a.GetVerb() == "update" {
			t.Fatal("stable observation caused a write")
		}
	}
	stale := root.DeepCopy()
	stale.SetGeneration(root.GetGeneration() + 1)
	if err = store.observe(ctx, stale); err == nil {
		t.Fatal("old observation published under a new generation")
	}
	// Exercise watch shutdown without relying on a wall clock timeout.
	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	dc.PrependWatchReactor(Resource.Resource, func(a ktest.Action) (bool, watch.Interface, error) {
		w := watch.NewRaceFreeFake()
		w.Stop()
		stop()
		return true, w, nil
	})
	if err = store.Run(watchCtx); err != nil {
		t.Fatal(err)
	}
	if err = dc.Resource(ServiceResource).Delete(ctx, "market-v1", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = store.Run(ctx); err == nil {
		t.Fatal("loss of a selected version did not stop the writer")
	}
	failed := read()
	if _, err = CompiledEpoch(failed); err == nil {
		t.Fatal("stale receipt remains usable")
	}
	for _, key := range []string{"httpSummary", "rules"} {
		if _, ok, _ := unstructured.NestedFieldNoCopy(failed.Object, "status", key); ok {
			t.Fatalf("stale diagnostic %s", key)
		}
	}
	if _, err = Open(ctx, kube, dc); err == nil {
		t.Fatal("restart reconstructed a missing service")
	}
}

type policyTransport func(*http.Request) (*http.Response, error)

func (f policyTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
