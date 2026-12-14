package platform

import (
	"encoding/json"
	"fmt"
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
	names := serviceNames()
	inputs := map[string]string{}
	merged := document{}
	for _, id := range names {
		o := &unstructured.Unstructured{}
		if err := o.UnmarshalJSON([]byte(parts[id])); err != nil {
			t.Fatal(err)
		}
		s := o.Object["spec"].(document)
		if err := fixtureLimits().collect(id, s, merged, nil); err != nil {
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
	if _, err := fixtureLimits().compileServices(names, func(id string) (string, bool) { s, ok := inputs[id]; return s, ok }); err != nil {
		t.Fatal(err)
	}

	seed, err := Seed()
	if err != nil || !reflect.DeepEqual(merged, seed.Object["spec"]) {
		t.Fatal("release lost or modified a rule")
	}
}

func TestReceiverAssignmentFollowsDestination(t *testing.T) {
	parts, err := reviewed()
	if err != nil {
		t.Fatal(err)
	}
	receiver := func(key string) (string, error) {
		for id, part := range parts {
			for family, value := range part["rules"].(document) {
				if grouped(family) && value.(document)[key] != nil {
					return id, nil
				}
			}
		}
		return "", fmt.Errorf("unknown receiver %s", key)
	}
	for key, want := range map[string]string{
		"market-status": "app-service", "app-service-market": "app-service", "market-bootstrap": "app-service",
		"market-desktop-read": "market", "os-protected.infisical-integration-reader-8080": "secrets", "integration-space-account": "integration",
		"desktop-headscale": "app-service", "os-network.headscale-desktop-8002": "headscale", "desktop-hami": "app-service",
		"kube-system.hami-webui-3000": "hami", "bfl-api-mtls": "bfl", "bfl-app-list-mtls": "app-service",
	} {
		if got, err := receiver(key); err != nil || got != want {
			t.Fatalf("receiver %s=%s, want %s: %v", key, got, want, err)
		}
	}
	if _, err := receiver("unreviewed-infisical"); err == nil {
		t.Fatal("assigned a new receiver by substring")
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
		if err := fixtureLimits().collect(test.id, part, document{}, nil); err == nil {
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
	names := serviceNames()
	parts, err := reviewed()
	if err != nil {
		t.Fatal(err)
	}
	rev, err := fixtureLimits().compileServices(names, func(id string) (string, bool) {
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
