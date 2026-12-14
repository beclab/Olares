package platform

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestRepairAfterSelectedReceiverLoss(t *testing.T) {
	ctx := t.Context()
	parts, err := Delivery()
	if err != nil {
		t.Fatal(err)
	}
	pins := map[string]types.UID{}
	var resources []runtime.Object
	var root *unstructured.Unstructured
	for id, raw := range parts {
		pins[id] = types.UID("seed-" + id)
		item := &unstructured.Unstructured{}
		if err = item.UnmarshalJSON([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		item.SetGeneration(1)
		item.SetUID(types.UID(id))
		item.SetResourceVersion("1")
		item.SetAnnotations(map[string]string{Binding: "install"})
		if id == "root" {
			root = item
			continue
		}
		if id == "secrets" {
			item.SetUID("replacement")
			item.SetName("secrets-v2")
			item.SetAnnotations(map[string]string{Binding: "install", Publisher: "publisher"})
			objectSpec(item)["rules"].(document)["receiverHTTP"].(document)["desktop-settings"] = []any{}
		}
		resources = append(resources, item)
	}
	for _, raw := range objectSpec(root)["services"].([]any) {
		row := raw.(document)
		row["uid"] = row["service"]
	}
	previous, err := bundle.RootDigest(objectSpec(root))
	if err != nil {
		t.Fatal(err)
	}
	root.SetAnnotations(map[string]string{Binding: "install", Pending: "repair"})
	pinned, _ := json.Marshal(pins)
	initial, _, err := parseDelivery(parts)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := permissionIndex(initial)
	if err != nil {
		t.Fatal(err)
	}
	kube := kubefake.NewSimpleClientset(&core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: controller, Namespace: "kube-system", UID: "install", Labels: map[string]string{"app.kubernetes.io/managed-by": controller}, Annotations: map[string]string{marker: "root", FirstDigest: previous, PermissionIndex: proof, Pins: string(pinned)}}})
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), append(resources, root)...)
	if _, err = Open(ctx, kube, dc); err == nil {
		t.Fatal("missing selected version was activated")
	}
	live, err := (liveReader{dc}).Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = CompiledEpoch(live); err == nil {
		t.Fatal("issued a receipt for a broken dependency")
	}
	part, err := (liveReader{dc}).Service(ctx, "secrets-v2")
	if err != nil {
		t.Fatal(err)
	}
	digest, err := bundle.ServiceDigest(objectSpec(part))
	if err != nil {
		t.Fatal(err)
	}
	next := runtime.DeepCopyJSON(objectSpec(root))
	for _, raw := range next["services"].([]any) {
		row := raw.(document)
		if row["service"] == "secrets" {
			row["uid"] = "replacement"
			row["name"] = "secrets-v2"
			row["digest"] = digest
		}
	}
	approved, err := bundle.RootDigest(next)
	if err != nil {
		t.Fatal(err)
	}
	change := policy("PlatformTrafficChange", "repair", document{"requester": "operator", "action": "Repair", "root": "root", "generation": int64(1), "installation": "install", "previous": previous, "selection": next, "digest": approved})
	change.SetUID("new-decision")
	change.SetGeneration(1)
	change.SetCreationTimestamp(meta.Now())
	change.SetAnnotations(map[string]string{Reviewer: "publisher"})
	decisions := dc.Resource(ChangeResource)
	if _, err = decisions.Create(ctx, change, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = RepairSelection(ctx, kube, dc); err == nil {
		t.Fatal("publisher approved own repair")
	}
	change.SetAnnotations(map[string]string{Reviewer: "independent"})
	change.SetCreationTimestamp(meta.NewTime(time.Now().Add(-time.Hour)))
	if _, err = decisions.Update(ctx, change, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = RepairSelection(ctx, kube, dc); err == nil {
		t.Fatal("expired repair was accepted")
	}
	change.SetCreationTimestamp(meta.Now())
	if _, err = decisions.Update(ctx, change, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = RepairSelection(ctx, kube, dc); err != nil {
		t.Fatal(err)
	}
	live, err = (liveReader{dc}).Root(ctx)
	if err != nil || live.GetUID() != root.GetUID() || live.GetAnnotations()[DecisionUID] != "new-decision" {
		t.Fatal("wrong repaired identity", err)
	}
	// The dynamic fake does not advance generation on a spec update.
	live.SetGeneration(2)
	if _, err = dc.Resource(Resource).Update(ctx, live, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = decision(ctx, dc, live, "repair", true); err == nil {
		t.Fatal("replayed consumed decision")
	}
	cm, err := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controller, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, got, err := resolve(ctx, dc, cm, live); err != nil || got != approved {
		t.Fatal("recovered selection did not compile", got, err)
	}
}
