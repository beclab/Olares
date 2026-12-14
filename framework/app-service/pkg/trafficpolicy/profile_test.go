package trafficpolicy

import (
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
)

func TestPolicyInventory(t *testing.T) {
	found := map[string]bool{}
	for _, profile := range []string{"os-framework", "launcher", "systemserver", "system-apps", "infisical"} {
		source := "user-space-alice"
		if profile == "os-framework" {
			source = profile
		}
		input := Inputs{Namespace: source, Tenant: "alice", AutheliaAccount: "authelia-backend"}
		for _, ns := range []string{"os-framework", "os-gateway", "os-protected", "user-space-alice", "user-system-alice", "os-gpu", "user-space-bob", "user-system-bob"} {
			names := Templates(profile, source, ns)
			if (ns == "os-gpu" || strings.HasSuffix(ns, "-bob")) && len(names) != 0 {
				t.Fatalf("%s escaped its target namespace", profile)
			}
			for _, name := range names {
				if found[name] {
					t.Fatalf("duplicate owner for %s", name)
				}
				found[name] = true
				if name == "direct-activation" {
					if profile != "os-framework" || ns != "os-framework" {
						t.Fatal("native rules delegated outside the framework")
					}
					continue
				}
				objects, err := Objects(name, input)
				if err != nil || len(objects) == 0 {
					t.Fatalf("%s: %v", name, err)
				}
				for _, o := range objects {
					if o.GetNamespace() != ns || o.GetName() == "" {
						t.Fatalf("invalid target for %s", name)
					}
					switch o.GetKind() {
					case "Server", "MeshTLSAuthentication", "AuthorizationPolicy", "HTTPRoute":
					default:
						t.Fatalf("unexpected resource %s", o.GetKind())
					}
				}
			}
		}
	}
	for _, name := range rules.MeshNames() {
		if !found[name] {
			t.Fatalf("unreachable profile %s", name)
		}
	}
	if len(Templates("os-framework", "user-space-alice", "os-gateway")) != 0 {
		t.Fatal("tenant enrolled a cluster profile")
	}
	for _, profile := range []string{"nonce-mesh", "bfl-api-mtls"} {
		for _, name := range []string{"default", "os-internal", "files-server", ""} {
			if _, err := Objects(profile, Inputs{Namespace: "user-space-alice", Tenant: "alice", AutheliaAccount: name}); err == nil || !strings.Contains(err.Error(), "unexpected ServiceAccount") {
				t.Fatalf("%s accepted unexpected Auth identity %q: %v", profile, name, err)
			}
		}
	}
}
