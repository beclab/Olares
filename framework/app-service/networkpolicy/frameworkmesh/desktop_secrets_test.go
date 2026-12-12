package frameworkmesh

import (
	"fmt"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDesktopSecretsContractRejectsDrift(t *testing.T) {
	allowList := func(path string) bool { return path == "/ListSecret" }
	if len(DesktopSecretsGrant("bad.tenant", allowList)) != 0 || len(DesktopSecretsGrant("alice", func(string) bool { return false })) != 0 {
		t.Fatal("invalid or ungranted tenant")
	}
	for _, tc := range []string{"accepted", "no route", "invalid rule", "unknown path", "wrong verb", "wrong workspace", "client selected header", "wrong authority", "missing peer", "other peer", "wrong output tenant", "other tenant", "unaccepted"} {
		t.Run(tc, func(t *testing.T) {
			objects := DesktopSecretsGrant("alice", allowList)
			server := listener(vaultServer)
			server.SetNamespace("os-protected")
			objects = append(objects, server)
			route := &objects[0]
			route.SetGeneration(2)
			route.Object["status"] = map[string]any{"parents": []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": policyGroup, "kind": "Server", "name": vaultServer}, "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
			spec := route.Object["spec"].(map[string]any)
			rule := spec["rules"].([]any)[0].(map[string]any)
			match := rule["matches"].([]any)[0].(map[string]any)
			switch tc {
			case "no route":
				route.SetName("unrelated")
			case "invalid rule":
				spec["rules"] = []any{}
			case "unknown path":
				match["path"].(map[string]any)["value"] = "/other"
			case "wrong verb":
				match["method"] = "GET"
			case "wrong workspace":
				match["queryParams"].([]any)[0].(map[string]any)["value"] = "dashboard"
			case "client selected header":
				delete(rule, "filters")
			case "wrong authority":
				spec["hostnames"] = []any{"infisical-service.os-protected", "secret.user-system-bob"}
			case "missing peer":
				delete(match, "headers")
			case "other peer":
				match["headers"].([]any)[0].(map[string]any)["value"] = "system-frontend.user-space-bob.serviceaccount.identity.os-mesh.cluster.local"
			case "wrong output tenant":
				filter := rule["filters"].([]any)[0].(map[string]any)["requestHeaderModifier"].(map[string]any)
				filter["set"].([]any)[0].(map[string]any)["value"] = "bob"
			case "other tenant":
				objects[1].Object["spec"] = DesktopSecretsGrant("bob", allowList)[1].Object["spec"]
			case "unaccepted":
				route.SetGeneration(3)
			}
			read := func(kind, name string) (*unstructured.Unstructured, error) {
				for i := range objects {
					if objects[i].GetKind() == kind && objects[i].GetName() == name {
						return &objects[i], nil
					}
				}
				return nil, fmt.Errorf("missing %s %s", kind, name)
			}
			got := DesktopSecretsReceiver("alice", read)
			if got != (tc == "accepted") {
				t.Fatalf("receiver accepted=%t", got)
			}
		})
	}
}
