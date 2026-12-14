package platform

import (
	"encoding/json"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"testing"
)

func TestReceiverBoundaries(t *testing.T) {
	for _, name := range []string{"empty", "unknown", "wider", "duplicate", "cross-entry", "prefix", "method", "narrow"} {
		base, err := reviewed()
		if err != nil {
			t.Fatal(err)
		}
		g := rules.ReceiverHTTP{}
		for _, spec := range base {
			if groups := spec["rules"].(document)["receiverHTTP"]; groups != nil {
				raw, err := json.Marshal(groups)
				if err != nil {
					t.Fatal(err)
				}
				if err = json.Unmarshal(raw, &g); err != nil {
					t.Fatal(err)
				}
			}
		}
		switch name {
		case "empty":
			delete(g, "files-client")
		case "unknown":
			g["files-admin"] = []rules.Operation{}
		case "wider":
			g["desktop-settings"][0].Path = "/"
		case "duplicate":
			g["files-client"] = append(g["files-client"], g["files-client"][0])
		case "cross-entry":
			g["files-share"] = g["files-private"]
		case "prefix":
			g["desktop-settings"][0].PathType = "PathPrefix"
		case "method":
			g["integration-space-account"][0].Method = "GET"
		case "narrow":
			g["files-share"] = []rules.Operation{}
			g["desktop-settings"] = g["desktop-settings"][:1]
		}
		_, err = compileBusiness(t, nil, func(id string, fields document) {
			groups, _ := fields["receiverHTTP"].(document)
			for key := range groups {
				if _, ok := g[key]; !ok {
					delete(groups, key)
					continue
				}
				groups[key] = g[key]
			}
			if id == "files" && name == "unknown" {
				groups["files-admin"] = g["files-admin"]
			}
		})
		if ok := err == nil; ok != (name == "narrow") {
			t.Errorf("validation for %s: %v", name, ok)
		}
	}
}

// A reviewed new installation may contain a new API. An ordinary publisher
// must not be able to introduce the very same API on an existing installation.
func TestReceiverOperationsComeOnlyFromEnrolledCRs(t *testing.T) {
	parts, err := reviewed()
	if err != nil {
		t.Fatal(err)
	}
	groups := parts["secrets"]["rules"].(document)["receiverHTTP"].(document)
	const group = "desktop-settings"
	const path = "/NewReviewedOperation"
	groups[group] = []any{document{"method": "POST", "pathType": "Exact", "path": path}}
	get := func(id string) (string, bool) { raw, err := json.Marshal(parts[id]); return string(raw), err == nil }
	if _, err := fixtureLimits().compileServices(serviceNames(), get); err == nil {
		t.Fatal("publisher enlarged permission ceiling")
	}
	initial, err := readBaseline(get)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := initial.compileServices(serviceNames(), get)
	if err != nil {
		t.Fatal(err)
	}
	restore, err := compileBusiness(t, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restore.Activate()
	rev.Activate()
	if ops := rules.Operations(group); len(ops) != 1 || ops[0].Path != path {
		t.Fatal("compiler retained a built-in API")
	}
	for _, bad := range []any{nil, []any{document{"method": "POST", "pathType": "Exact", "path": "/ListSecret"}}} {
		groups[group] = bad
		if _, err = initial.compileServices(serviceNames(), get); err == nil {
			t.Fatal("restored a revoked operation")
		}
	}
	groups[group] = []any{}
	revoked, err := initial.compileServices(serviceNames(), get)
	if err != nil {
		t.Fatal(err)
	}
	revoked.Activate()
	if len(rules.Operations(group)) != 0 {
		t.Fatal("empty grant fell back to the release")
	}
}
