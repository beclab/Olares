package platform

import (
	"encoding/json"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"reflect"
	"testing"
)

func TestDelivery(t *testing.T) {
	parts, err := Delivery()
	if err != nil {
		t.Fatal(err)
	}
	names, err := serviceNames()
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]string{}
	merged := document{}
	for _, id := range names {
		o := &unstructured.Unstructured{}
		if err := o.UnmarshalJSON([]byte(parts[id])); err != nil {
			t.Fatal(err)
		}
		s := o.Object["spec"].(document)
		if err := collect(id, s, merged); err != nil {
			t.Fatal(err)
		}
		raw, err := o.MarshalJSON()
		if err != nil || string(raw) != parts[id] {
			t.Fatalf("round trip: %s", id)
		}
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		inputs[id] = string(b)
		t.Log(id, len(raw))
	}
	if _, err := compileServices(names, func(id string) (string, bool) { s, ok := inputs[id]; return s, ok }); err != nil {
		t.Fatal(err)
	}
	delete(merged, "receiverHTTP")
	seed, err := Seed()
	if err != nil || !reflect.DeepEqual(merged, seed.Object["spec"]) {
		t.Fatal("release lost or modified a rule")
	}
}

func TestReceiverCannotChangeAnotherListener(t *testing.T) {
	defaults, err := reviewed()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id   string
		edit func(document)
	}{
		{"secrets", func(r document) { delete(r, "receiverHTTP") }},
		{"secrets", func(r document) {
			r["receiverHTTP"].(document)["desktop-settings"] = []any{document{"method": "POST", "path": "/admin", "pathType": "Exact"}}
		}},
		{"secrets", func(r document) { r["listeners"].(document)["infisical-vault"].(document)["port"] = int64(9091) }},
		{"market", func(r document) { r["frameworkHTTP"].(document)["market-directory"] = []any{document{"path": "/"}} }},
		{"platform", func(r document) { r["defaultApproval"].(document)["ownership"] = "Platform" }},
		{"vault", func(r document) { r["activation"] = document{} }},
		{"files", func(r document) { r["receiverHTTP"].(document)["files-client"] = nil }},
	} {
		part := runtime.DeepCopyJSON(defaults[test.id])
		test.edit(part["rules"].(document))
		if err := collect(test.id, part, document{}); err == nil {
			t.Errorf("%s crossed the release boundary", test.id)
		}
	}
}

func TestNoEmptyMarketRouteOnWithdrawal(t *testing.T) {
	seed, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	original, _, err := Compile(seed)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Activate()
	names, err := serviceNames()
	if err != nil {
		t.Fatal(err)
	}
	parts, err := reviewed()
	if err != nil {
		t.Fatal(err)
	}
	rev, err := compileServices(names, func(id string) (string, bool) {
		part := runtime.DeepCopyJSON(parts[id])
		if id == "market" {
			groups := part["rules"].(document)["frameworkHTTP"].(document)
			for _, key := range []string{"market-desktop-read", "market-desktop-write", "market-directory", "market-chart"} {
				groups[key] = []any{}
			}
		}
		b, e := json.Marshal(part)
		return string(b), e == nil
	})
	if err != nil {
		t.Fatal(err)
	}
	rev.Activate()
	if len(frameworkmesh.DesktopMarketGrant("alice", true))+len(frameworkmesh.MarketDirectoryGrants("alice", true)) != 0 {
		t.Fatal("withdrawal left an unrestricted market route")
	}
}
