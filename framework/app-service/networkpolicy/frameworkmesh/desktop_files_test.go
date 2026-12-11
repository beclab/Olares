package frameworkmesh

import (
	"fmt"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDesktopFilesRequiresAcceptedTenantBoundReceiver(t *testing.T) {
	for _, entry := range []string{"private", "share", "settings", "client", "desktop"} {
		t.Run(entry, func(t *testing.T) {
			objects := append(DesktopFilesGrant("alice", entry), listener(FilesDesktopServer))
			if len(objects) != 4 {
				t.Fatal("missing Files identity, route or listener")
			}
			route := &objects[0]
			if entry == "desktop" || entry == "share" {
				rules, _, err := unstructured.NestedSlice(route.Object, "spec", "rules")
				if err != nil || len(rules) != 1 {
					t.Fatal("invalid Files route rules", err)
				}
				matches := rules[0].(map[string]any)["matches"].([]any)
				for _, raw := range matches {
					path, _, _ := unstructured.NestedString(raw.(map[string]any), "path", "value")
					if (entry == "desktop") != (path == "/seahub") {
						t.Fatalf("unexpected path %q for %s", path, entry)
					}
				}
			}
			route.SetGeneration(2)
			route.Object["status"] = map[string]any{"parents": []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": policyGroup, "kind": "Server", "name": FilesDesktopServer}, "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
			read := func(kind, name string) (*unstructured.Unstructured, error) {
				for i := range objects {
					if objects[i].GetKind() == kind && objects[i].GetName() == name {
						return &objects[i], nil
					}
				}
				return nil, fmt.Errorf("missing %s/%s", kind, name)
			}
			if !DesktopFilesReceiver("alice", entry, read) || DesktopFilesReceiver("bob", entry, read) {
				t.Fatal("wrong tenant transport")
			}
			objects[1].Object["spec"] = DesktopFilesGrant("bob", entry)[1].Object["spec"]
			if DesktopFilesReceiver("alice", entry, read) {
				t.Fatal("accepted different workload account")
			}
			objects[1] = DesktopFilesGrant("alice", entry)[1]
			route.SetGeneration(3)
			if DesktopFilesReceiver("alice", entry, read) {
				t.Fatal("accepted stale route")
			}
		})
	}
}
