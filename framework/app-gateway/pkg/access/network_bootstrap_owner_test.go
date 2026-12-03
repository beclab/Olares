package access

import (
	"io"
	"os"
	"testing"

	"github.com/google/cel-go/cel"
	"gopkg.in/yaml.v3"
)

func TestNetworkBootstrapAdmissionProtectsInstallerOwnership(t *testing.T) {
	file, err := os.Open("../../../../build/base-package/wizard/config/network-policy-controller.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	var policy, binding map[string]any
	for {
		var obj map[string]any
		err := decoder.Decode(&obj)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch obj["kind"] {
		case "ValidatingAdmissionPolicy":
			policy = obj
		case "ValidatingAdmissionPolicyBinding":
			binding = obj
		}
	}
	if meshField(t, policy, "metadata", "name") != meshField(t, binding, "spec", "policyName") ||
		meshField(t, binding, "spec", "validationActions").([]any)[0] != "Deny" {
		t.Fatal("bootstrap ownership protection is not enforced")
	}
	env, err := cel.NewEnv(cel.Variable("namespaceObject", cel.DynType), cel.Variable("request", cel.DynType), cel.Variable("object", cel.DynType), cel.Variable("oldObject", cel.DynType), cel.Variable("variables", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	compile := func(item any) cel.Program {
		t.Helper()
		ast, issues := env.Compile(meshField(t, item, "expression").(string))
		if issues.Err() != nil {
			t.Fatal(issues.Err())
		}
		program, err := env.Program(ast)
		if err != nil {
			t.Fatal(err)
		}
		return program
	}
	var programs []cel.Program
	var names []string
	for _, item := range meshField(t, policy, "spec", "variables").([]any) {
		names = append(names, meshField(t, item, "name").(string))
		programs = append(programs, compile(item))
	}
	var validations []cel.Program
	for _, item := range meshField(t, policy, "spec", "validations").([]any) {
		validations = append(validations, compile(item))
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
		{runtimeUser, "os-gateway", "olares-namespace-default-deny-ingress", true},
		{runtimeUser, "os-framework", "olares-platform-linkerd-identity", false},
		{runtimeUser, "user-system-alice", "app-np", true},
		{runtimeUser, "user-space-alice", "transport-internal-udp", true},
		{runtimeUser, "os-framework", "market-backend-tenant-alice", true},
		{runtimeUser, "user-system-alice", "olares-route-tenant-ingress", false},
		{"system:serviceaccount:kube-system:olares-network-policy", "user-system-alice", "transport-internal-udp", false},
		{"system:serviceaccount:user-space-alice:default", "user-space-alice", "transport-internal-udp", true},
		{"system:serviceaccount:user-space-alice:default", "user-space-alice", "olares-namespace-default-deny-ingress", true},
		{"installation-admin", "os-mesh", "olares-platform-linkerd-identity", false},
	} {
		for _, create := range []bool{false, true} {
			request := map[string]any{
				"userInfo": map[string]any{"username": tc.user, "groups": []string{"system:authenticated"}}, "namespace": tc.namespace, "name": tc.name,
			}
			var object any
			if create {
				request["name"] = ""
				object = map[string]any{"metadata": map[string]string{"name": tc.name}}
			}
			oldObj := any(nil)
			request["operation"] = "CREATE"
			if !create {
				request["operation"] = "DELETE"
				oldObj = map[string]any{"metadata": map[string]any{"name": tc.name}}
			}
			values := map[string]any{"request": request, "object": object, "oldObject": oldObj, "namespaceObject": map[string]any{"metadata": map[string]any{}}}
			vars := map[string]any{}
			values["variables"] = vars
			for i, program := range programs {
				result, _, err := program.Eval(values)
				if err != nil {
					t.Fatal(err)
				}
				vars[names[i]] = result.Value()
			}
			blocked := false
			for _, validation := range validations {
				allow, _, err := validation.Eval(values)
				if err != nil {
					t.Fatal(err)
				}
				blocked = blocked || allow.Value() != true
			}
			if blocked != tc.blocked {
				t.Fatalf("user=%s namespace=%s name=%s create=%t: blocked=%t", tc.user, tc.namespace, tc.name, create, blocked)
			}

		}
	}
}
