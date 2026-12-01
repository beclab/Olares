package access

import (
	"os"
	"testing"

	"github.com/google/cel-go/cel"
	"gopkg.in/yaml.v3"
)

func TestNetworkBootstrapAdmissionProtectsInstallerOwnership(t *testing.T) {
	file, err := os.Open("../../../../build/base-package/wizard/config/settings/templates/network-bootstrap-owner.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	var policy, binding map[string]any
	if err := decoder.Decode(&policy); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&binding); err != nil {
		t.Fatal(err)
	}
	if meshField(t, policy, "metadata", "name") != meshField(t, binding, "spec", "policyName") ||
		meshField(t, binding, "spec", "validationActions").([]any)[0] != "Deny" ||
		meshField(t, policy, "spec", "validations").([]any)[0].(map[string]any)["expression"] != "false" {
		t.Fatal("bootstrap ownership protection is not enforced")
	}
	env, err := cel.NewEnv(cel.Variable("request", cel.DynType), cel.Variable("object", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	condition := meshField(t, policy, "spec", "matchConditions").([]any)[0]
	ast, issues := env.Compile(meshField(t, condition, "expression").(string))
	if issues.Err() != nil {
		t.Fatal(issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	const runtimeUser = "system:serviceaccount:os-framework:os-internal"
	for _, tc := range []struct {
		user, namespace, name string
		blocked               bool
	}{
		{runtimeUser, "os-mesh", "olares-platform-linkerd-identity", true},
		{runtimeUser, "os-mesh", "olares-platform-linkerd-discovery", true},
		{runtimeUser, "os-mesh", "olares-bootstrap-linkerd-certificate-api", true},
		{runtimeUser, "os-gateway", "olares-platform-gateway-mesh-callers", true},
		{runtimeUser, "os-gateway", "olares-namespace-default-deny-ingress", false},
		{runtimeUser, "os-framework", "olares-platform-linkerd-identity", false},
		{"installation-admin", "os-mesh", "olares-platform-linkerd-identity", false},
	} {
		for _, create := range []bool{false, true} {
			request := map[string]any{
				"userInfo": map[string]string{"username": tc.user}, "namespace": tc.namespace, "name": tc.name,
			}
			var object any
			if create {
				request["name"] = ""
				object = map[string]any{"metadata": map[string]string{"name": tc.name}}
			}
			got, _, err := program.Eval(map[string]any{"request": request, "object": object})
			if err != nil || got.Value() != tc.blocked {
				t.Fatalf("bootstrap ownership match for %+v create=%v: %v, %v", tc, create, got, err)
			}
		}
	}
}
