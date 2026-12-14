package platform

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func TestReleaseDocuments(t *testing.T) {
	files, err := Delivery()
	if err != nil {
		t.Fatal(err)
	}
	_, err = ValidateDelivery(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(map[string]string){
		func(m map[string]string) { delete(m, "root") },
		func(m map[string]string) { delete(m, "auth") },
		func(m map[string]string) { m["root"] += "{}" },
		func(m map[string]string) { m["market"] = strings.Replace(m["market"], "{", "{\"metadata\":{},", 1) },
		func(m map[string]string) { m["auth"] = strings.Replace(m["auth"], "{", "{\"status\":{},", 1) },
		func(m map[string]string) {
			m["files"] = strings.Replace(m["files"], "\"metadata\":{", "\"metadata\":{\"uid\":\"foreign\",", 1)
		},
		func(m map[string]string) { m["auth"] = m["secrets"] },
		func(m map[string]string) { m["root"] = strings.Replace(m["root"], "sha256:", "sha256:bad", 1) },
		func(m map[string]string) { m["root"] = strings.Replace(m["root"], "true", "false", 1) },
		func(m map[string]string) { m["auth"] += string([]byte{0xff}) },
		func(m map[string]string) { m["market"] = strings.Repeat("x", bundle.MaxSpecBytes+1) },
	} {
		bad := maps.Clone(files)
		edit(bad)
		if DeliveryDigest(files) == DeliveryDigest(bad) {
			t.Fatal("delivery did not bind every byte")
		}
		_, err = ValidateDelivery(bad)
		if err == nil {
			t.Fatal("invalid traffic package accepted")
		}
	}
	files["auth"] += strings.Repeat(" ", bundle.MaxSpecBytes-len(files["auth"]))
	_, err = ValidateDelivery(files)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallerCanShipOptionalReceiverAndWithdrawPermission(t *testing.T) {
	parts, err := reviewed()
	if err != nil {
		t.Fatal(err)
	}
	changed := map[string]document{"svc-reports": businessSpec()}
	for k, v := range parts {
		changed[k] = runtime.DeepCopyJSON(v)
	}
	changed["secrets"]["rules"].(document)["receiverHTTP"].(document)["desktop-settings"] = []any{}
	docs := map[string]string{}
	refs := []any{}
	for _, id := range slices.Sorted(maps.Keys(changed)) {
		spec := changed[id]
		digest, err := bundle.ServiceDigest(spec)
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, document{"service": id, "name": id + "-v1", "digest": digest})
		b, err := policy("ServiceTrafficPolicy", id+"-v1", spec).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		docs[id] = string(b)
	}
	raw, err := policy("PlatformTrafficPolicy", Name, document{"defaultDeny": true, "services": refs}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	docs["root"] = string(raw)
	pins := map[string]types.UID{}
	var seeds []runtime.Object
	for id, raw := range docs {
		pins[id] = types.UID("seed-" + id)
		seeds = append(seeds, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: SeedPrefix + id, Namespace: "kube-system", UID: pins[id], Labels: map[string]string{"app.kubernetes.io/managed-by": controller}}, Immutable: ptr.To(true), Data: map[string]string{SeedKey: raw}})
	}
	pinned, err := json.Marshal(pins)
	if err != nil {
		t.Fatal(err)
	}
	record := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{UID: "install", Annotations: map[string]string{Pins: string(pinned), ReleaseDigest: DeliveryDigest(docs)}}}
	kube := kubefake.NewSimpleClientset(seeds...)
	staged, err := readDelivery(t.Context(), kube, record)
	if err != nil {
		t.Fatal(err)
	}
	if staged["svc-reports"].GetAnnotations()[Binding] != "install" {
		t.Fatal("missing installation identity")
	}
	if !reflect.DeepEqual(changed["secrets"], objectSpec(staged["secrets"])) {
		t.Fatal("withdrawal was not honored")
	}
	record.Annotations[ReleaseDigest] = "mismatch"
	_, err = readDelivery(t.Context(), kube, record)
	if err == nil || !strings.Contains(err.Error(), "staged traffic release changed") {
		t.Fatalf("expected refusal, got %v", err)
	}
	record.Annotations[ReleaseDigest] = DeliveryDigest(docs)
	pins["root"] = "foreign"
	pinned, err = json.Marshal(pins)
	if err != nil {
		t.Fatal(err)
	}
	record.Annotations[Pins] = string(pinned)
	_, err = readDelivery(t.Context(), kube, record)
	if err == nil || !strings.Contains(err.Error(), "replaced release document") {
		t.Fatalf("expected refusal, got %v", err)
	}
}
