package access

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"gopkg.in/yaml.v3"
)

func TestAutheliaStartupWaitsForTCPAfterLinkerd(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "../../../..")
	for _, tc := range []struct {
		path, deployment, targets string
	}{
		{
			path:       "framework/authelia/.olares/config/user/helm-charts/auth/templates/auth_deploy.yaml",
			deployment: "authelia-deployment",
			targets:    "authelia-backend.os-framework:9091",
		},
		{
			path:       "apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml",
			deployment: "olares-app-deployment",
			targets: "authelia-backend.os-framework:9091," +
				"nats.os-platform:4222",
		},
	} {
		t.Run(tc.deployment, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(root, tc.path))
			if err != nil {
				t.Fatal(err)
			}
			_, deployment, found := strings.Cut(string(data), "kind: Deployment\nmetadata:\n  name: "+tc.deployment+"\n")
			metadata, containers, hasInit := strings.Cut(deployment, "      initContainers:\n")
			init, _, hasApp := strings.Cut(containers, "\n      containers:")
			if !found || !hasInit || !hasApp {
				t.Fatal("could not locate the init containers in the deployment template")
			}
			for _, annotation := range []string{
				`linkerd.io/inject: enabled`,
				`config.linkerd.io/proxy-enable-native-sidecar: "true"`,
				`config.linkerd.io/default-inbound-policy: cluster-authenticated`,
				`traffic.olares.io/mtls-mode: Required`,
			} {
				if !strings.Contains(metadata, "\n        "+annotation+"\n") {
					t.Errorf("missing Pod annotation %s", annotation)
				}
			}
			var probes []struct {
				Name            string   `yaml:"name"`
				Image           string   `yaml:"image"`
				ImagePullPolicy string   `yaml:"imagePullPolicy"`
				Command         []string `yaml:"command"`
				Args            []string `yaml:"args"`
			}
			if err := yaml.Unmarshal([]byte(init), &probes); err != nil {
				t.Fatal(err)
			}
			if len(probes) == 0 {
				t.Fatal("no init containers found")
			}
			probe := probes[0]
			if probe.Name != "check-auth" || probe.Image != "owncloudci/wait-for:latest" ||
				probe.ImagePullPolicy != "IfNotPresent" || len(probe.Command) != 0 ||
				!reflect.DeepEqual(probe.Args, []string{"-it", tc.targets}) {
				t.Fatalf("unexpected check-auth startup contract: %+v", probe)
			}
		})
	}
}

func TestEntryMTLSIsScopedToTheDedicatedListener(t *testing.T) {
	channel := readMeshManifest(t, "l4-mtls-channel.yaml")
	proxy := readMeshManifest(t, "envoyproxy.yaml")["EnvoyProxy"]
	if got := meshField(t, proxy, "spec", "provider", "kubernetes", "envoyServiceAccount", "name"); got != "app-gateway-proxy" {
		t.Fatalf("unexpected Entry proxy ServiceAccount: %v", got)
	}
	service := channel["Service"]
	ports := meshField(t, service, "spec", "ports").([]any)
	if len(ports) != 2 {
		t.Fatalf("unexpected Entry Service ports %v", ports)
	}
	for i, tc := range []struct {
		port                    int
		server, policy, section string
	}{
		{8443, "app-gateway-entry-mtls", "app-gateway-l4-entry-mtls", "l4-mtls"},
		{9444, "app-gateway-entry-authz", "app-gateway-l4-authz-mtls", "l4-authz"},
	} {
		server := channel["Server/"+tc.server]
		policy := channel["ClientTrafficPolicy/"+tc.policy]
		if meshField(t, ports[i], "port") != tc.port || meshField(t, ports[i], "targetPort") != tc.port ||
			meshField(t, server, "spec", "port") != tc.port || meshField(t, server, "spec", "proxyProtocol") != "TLS" ||
			meshField(t, server, "spec", "accessPolicy") != "all-unauthenticated" ||
			!reflect.DeepEqual(meshField(t, server, "spec", "podSelector", "matchLabels"), meshField(t, service, "spec", "selector")) {
			t.Fatalf("Entry Service and Linkerd exception disagree for %s", tc.section)
		}
		if meshField(t, policy, "spec", "targetRef", "sectionName") != tc.section ||
			meshField(t, policy, "spec", "tls", "clientValidation", "mode") != "RequireAndVerify" {
			t.Fatalf("Envoy must require L4 mTLS on %s", tc.section)
		}
		names := meshField(t, policy, "spec", "tls", "clientValidation", "subjectAltNames", "dnsNames").([]any)
		if len(names) != 1 || meshField(t, names[0], "type") != "Exact" || meshField(t, names[0], "value") != "l4-bfl-proxy.entry.client" {
			t.Fatalf("unexpected Entry client identities %v", names)
		}
	}
	gw := readMeshManifest(t, "gateway.yaml")["Gateway"]
	frontend := meshField(t, gw, "spec", "tls", "frontend", "perPort").([]any)
	if len(frontend) != 1 || meshField(t, frontend[0], "port") != 9444 ||
		meshField(t, frontend[0], "tls", "validation", "mode") != "AllowValidOnly" {
		t.Fatal("the authorization listener must require native frontend TLS validation")
	}
	if meshField(t, proxy, "spec", "provider", "kubernetes", "envoyService", "type") != "ClusterIP" {
		t.Fatal("the gateway must not provision a public LoadBalancer alongside L4")
	}
	annotations := meshField(t, proxy, "spec", "provider", "kubernetes", "envoyDeployment", "pod", "annotations").(map[string]any)
	if annotations["config.linkerd.io/default-inbound-policy"] != "cluster-authenticated" ||
		annotations["linkerd.io/inject"] != "enabled" ||
		annotations["config.linkerd.io/skip-inbound-ports"] != nil ||
		annotations["config.linkerd.io/opaque-ports"] != "19001" {
		t.Fatalf("unexpected AGW mesh posture %v", annotations)
	}
}

func TestInternalAccessGatewayUsesActualEnvoyListenerPort(t *testing.T) {
	resources := readMeshManifest(t, "access-internal-gateway.yaml")
	listeners := meshField(t, resources["Gateway"], "spec", "listeners").([]any)
	ports := meshField(t, resources["Service"], "spec", "ports").([]any)
	if len(listeners) != 1 || len(ports) != 1 ||
		meshField(t, listeners[0], "port") != 8080 ||
		meshField(t, ports[0], "targetPort") != 8080 ||
		meshField(t, resources["Server"], "spec", "port") != 8080 {
		t.Fatal("internal access Gateway, Service, and Linkerd Server must agree on Envoy's unprivileged listener")
	}
}

func TestHTTPMeshAdmissionIsBoundAndFailClosed(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	data, err := os.Open(filepath.Join(filepath.Dir(file), "../../.olares/config/cluster/deploy/http-mesh-admission.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()

	decoder := yaml.NewDecoder(data)
	policies, bindings := map[string]bool{}, map[string]bool{}
	for {
		var doc map[string]any
		if err := decoder.Decode(&doc); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		name := meshField(t, doc, "metadata", "name").(string)
		switch doc["kind"] {
		case "ValidatingAdmissionPolicy":
			if meshField(t, doc, "spec", "failurePolicy") != "Fail" {
				t.Fatalf("%s must fail closed", name)
			}
			policies[name] = true
		case "ValidatingAdmissionPolicyBinding":
			if meshField(t, doc, "spec", "policyName") != name ||
				!reflect.DeepEqual(meshField(t, doc, "spec", "validationActions"), []any{"Deny", "Audit"}) {
				t.Fatalf("unexpected enforcement for %s", name)
			}
			bindings[name] = true
		default:
			t.Fatalf("unexpected resource %v", doc["kind"])
		}
	}
	want := map[string]bool{
		"olares-http-mesh-pods":               true,
		"olares-http-mesh-namespace-servers":  true,
		"olares-entry-mtls-client-validation": true,
		"olares-l4-authz-route-writer":        true,
		"olares-entry-mtls-tenant-context":    true,
	}
	if !reflect.DeepEqual(policies, want) || !reflect.DeepEqual(bindings, want) {
		t.Fatalf("missing admission policies or bindings: %v %v", policies, bindings)
	}
}

func TestBFLStrictEnrollmentRequiresDenyFallback(t *testing.T) {
	const label = "traffic.olares.io/bfl-api-mtls"
	resources := readMeshManifest(t, "http-mesh-admission.yaml")
	policy := resources["ValidatingAdmissionPolicy/olares-http-mesh-pods"]
	conditions := meshField(t, policy, "spec", "matchConditions").([]any)
	match := meshField(t, conditions[0], "expression").(string)
	for _, object := range []string{"object", "oldObject"} {
		if !strings.Contains(match, object+".metadata.labels['"+label+"'] == 'required'") {
			t.Fatalf("strict BFL admission must cover %s", object)
		}
	}
	variables := meshField(t, policy, "spec", "variables").([]any)
	var expression string
	for _, variable := range variables {
		if meshField(t, variable, "name") == "inboundPolicy" {
			expression = meshField(t, variable, "expression").(string)
			break
		}
	}
	if expression == "" {
		t.Fatal("missing inboundPolicy expression")
	}
	env, err := cel.NewEnv(cel.Variable("variables", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(expression)
	if issues.Err() != nil {
		t.Fatal(issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                                                                                  string
		bflAPI, internalGateway, systemServer, strictAuthBackend, strictNamespace, strictTAPR bool
		want                                                                                  string
	}{
		{"ordinary workload", false, false, false, false, false, false, "cluster-authenticated"},
		{"BFL API", true, false, false, false, false, false, "deny"},
		{"internal gateway", false, true, false, false, false, false, "deny"},
		{"system-server", false, false, true, false, false, false, "deny"},
		{"BFL API and internal gateway", true, true, false, false, false, false, "deny"},
		{"BFL API and system-server", true, false, true, false, false, false, "deny"},
		{"internal gateway and system-server", false, true, true, false, false, false, "deny"},
		{"all protected workloads", true, true, true, false, false, false, "deny"},
		{"strict Auth backend", false, false, false, true, false, false, "deny"},
		{"dedicated system namespace", false, false, false, false, true, false, "deny"},
		{"TAPR HTTP", false, false, false, false, false, true, "deny"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, _, err := program.Eval(map[string]any{"variables": map[string]any{
				"bflAPI": tc.bflAPI, "internalGateway": tc.internalGateway, "systemServer": tc.systemServer, "strictAuthBackend": tc.strictAuthBackend,
				"strictNamespace": tc.strictNamespace, "strictTAPR": tc.strictTAPR,
			}})
			if err != nil {
				t.Fatal(err)
			}
			if value.Value() != tc.want {
				t.Fatalf("inbound policy = %v, want %s", value.Value(), tc.want)
			}
		})
	}
}

func TestNamespaceHTTPMeshServerAdmission(t *testing.T) {
	resources := readMeshManifest(t, "http-mesh-admission.yaml")
	policy := resources["ValidatingAdmissionPolicy/olares-http-mesh-namespace-servers"]
	pods := resources["ValidatingAdmissionPolicy/olares-http-mesh-pods"]
	env, err := cel.NewEnv(cel.Variable("namespaceObject", cel.DynType),
		cel.Variable("object", cel.DynType), cel.Variable("variables", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	compile := func(expr any) cel.Program {
		t.Helper()
		ast, issues := env.Compile(expr.(string))
		if issues.Err() != nil {
			t.Fatal(issues.Err())
		}
		program, err := env.Program(ast)
		if err != nil {
			t.Fatal(err)
		}
		return program
	}
	eval := func(t *testing.T, program cel.Program, activation map[string]any) bool {
		t.Helper()
		result, _, err := program.Eval(activation)
		if err != nil {
			t.Fatal(err)
		}
		return result.Value().(bool)
	}
	entry := func(resource map[string]any, field string, index int) any {
		return meshField(t, meshField(t, resource, "spec", field).([]any)[index], "expression")
	}
	match := compile(entry(policy, "matchConditions", 0))
	serverStrict := compile(entry(policy, "variables", 0))
	serverPolicy := compile(entry(policy, "validations", 0))
	meshRequired := compile(entry(pods, "variables", 0))
	podStrict := compile(entry(pods, "variables", 1))

	const convergence = "traffic.olares.io/http-mesh-convergence"
	const deny = "traffic.olares.io/http-mesh-default-deny"
	const shared = "app.bytetrade.io/app-shared"
	for _, tc := range []struct {
		name   string
		labels map[string]string
		mesh   bool
		strict bool
	}{
		{"platform exception", map[string]string{}, false, false},
		{"shared", map[string]string{convergence: "required", shared: "true"}, true, false},
		{"private", map[string]string{convergence: "required"}, true, true},
		{"shared with explicit deny", map[string]string{shared: "true", deny: "required"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			activation := map[string]any{"namespaceObject": map[string]any{
				"metadata": map[string]any{"labels": tc.labels},
			}}
			if eval(t, match, activation) != tc.mesh || eval(t, meshRequired, activation) != tc.mesh ||
				eval(t, podStrict, activation) != tc.strict {
				t.Fatal("namespace enrollment differs from the expected transport and authorization")
			}
			if !tc.mesh {
				return
			}
			strict := eval(t, serverStrict, activation)
			if strict != tc.strict {
				t.Fatal("Server and Pod authorization defaults differ")
			}
			activation["variables"] = map[string]any{"strictNamespace": strict}
			for _, access := range []string{"", "deny", "cluster-authenticated", "all-unauthenticated"} {
				spec := map[string]any{}
				if access != "" {
					spec["accessPolicy"] = access
				}
				activation["object"] = map[string]any{"spec": spec}
				want := access == "" || access == "deny" || (access == "cluster-authenticated" && !strict)
				if eval(t, serverPolicy, activation) != want {
					t.Errorf("wrong admission for accessPolicy %q, want %v", access, want)
				}
			}
		})
	}
}

func readMeshManifest(t *testing.T, name string) map[string]map[string]any {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../../.olares/config/cluster/deploy", name))
	if err != nil {
		t.Fatal(err)
	}
	if name == "access-internal-gateway.yaml" || name == "l4-mtls-channel.yaml" {
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../../../../build/base-package/wizard/config/traffic-policy/services/platform.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var release struct {
			Spec struct {
				Service string
				Rules   struct {
					Mesh map[string]struct{ Objects []json.RawMessage } `json:"meshManifests"`
				}
			}
		}
		if err := json.Unmarshal(raw, &release); err != nil {
			t.Fatal(err)
		}
		objects := release.Spec.Rules.Mesh[strings.TrimSuffix(name, ".yaml")].Objects
		if release.Spec.Service != "platform" || len(objects) == 0 {
			t.Fatalf("missing reviewed mesh rule %s", name)
		}
		for _, object := range objects {
			data = append(append(data, []byte("\n---\n")...), object...)
		}
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	resources := make(map[string]map[string]any)
	for {
		var doc map[string]any
		if err := decoder.Decode(&doc); err == io.EOF {
			return resources
		} else if err != nil {
			t.Fatal(err)
		}
		kind := meshField(t, doc, "kind").(string)
		resources[kind] = doc
		resources[kind+"/"+meshField(t, doc, "metadata", "name").(string)] = doc
	}
}

func meshField(t *testing.T, object any, path ...string) any {
	t.Helper()
	for _, name := range path {
		fields, ok := object.(map[string]any)
		if !ok || fields[name] == nil {
			t.Fatalf("missing field %s in path %v", name, path)
		}
		object = fields[name]
	}
	return object
}

func TestL4ReadsOnlySystemEntryReadinessNames(t *testing.T) {
	resources := readMeshManifest(t, "l4-mtls-channel.yaml")
	role := resources["ClusterRole/olares-l4-system-entry-readiness"]
	rules := meshField(t, role, "rules").([]any)
	if len(rules) != 1 ||
		!reflect.DeepEqual(meshField(t, rules[0], "apiGroups"), []any{"gateway.olares.io"}) ||
		!reflect.DeepEqual(meshField(t, rules[0], "resources"), []any{"sharedrouteregistries"}) ||
		!reflect.DeepEqual(meshField(t, rules[0], "resourceNames"), []any{"sys-auth", "sys-desktop"}) ||
		!reflect.DeepEqual(meshField(t, rules[0], "verbs"), []any{"get"}) {
		t.Fatalf("L4 received broader access than required: %v", rules)
	}
	binding := resources["ClusterRoleBinding/olares-l4-system-entry-readiness"]
	subjects := meshField(t, binding, "subjects").([]any)
	if len(subjects) != 1 || meshField(t, subjects[0], "kind") != "ServiceAccount" ||
		meshField(t, subjects[0], "namespace") != "os-network" || meshField(t, subjects[0], "name") != "os-network-internal" ||
		meshField(t, binding, "roleRef", "name") != "olares-l4-system-entry-readiness" {
		t.Fatalf("unexpected role binding: %v", binding)
	}
}

func TestEntryPatchWriterAdmission(t *testing.T) {
	config := readMeshManifest(t, "eg-control-plane.yaml")["ConfigMap/envoy-gateway-config"]
	var gateway map[string]any
	if err := yaml.Unmarshal([]byte(meshField(t, config, "data", "envoy-gateway.yaml").(string)), &gateway); err != nil {
		t.Fatal(err)
	}
	if meshField(t, gateway, "extensionApis", "enableEnvoyPatchPolicy") != true {
		t.Fatal("installed gateway would ignore Entry authorization patches")
	}
	if !slices.Contains(meshField(t, gateway, "runtimeFlags", "disabled").([]any), "XDSNameSchemeV2") {
		t.Fatal("Entry patch listener names do not match the gateway naming scheme")
	}
	policy := readMeshManifest(t, "http-mesh-admission.yaml")["ValidatingAdmissionPolicy/olares-entry-mtls-tenant-context"]
	var matched bool
	for _, rule := range meshField(t, policy, "spec", "matchConstraints", "resourceRules").([]any) {
		if reflect.DeepEqual(meshField(t, rule, "apiGroups"), []any{"gateway.envoyproxy.io"}) && slices.Contains(meshField(t, rule, "resources").([]any), "envoypatchpolicies") &&
			reflect.DeepEqual(meshField(t, rule, "operations"), []any{"CREATE", "UPDATE", "DELETE"}) {
			matched = true
		}
	}
	if !matched {
		t.Fatal("patch writes are outside admission")
	}
	env, err := cel.NewEnv(cel.Variable("request", cel.DynType), cel.Variable("object", cel.DynType), cel.Variable("oldObject", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	program := func(field string) cel.Program {
		t.Helper()
		expr := meshField(t, meshField(t, policy, "spec", field).([]any)[0], "expression").(string)
		ast, issues := env.Compile(expr)
		if issues.Err() != nil {
			t.Fatal(issues.Err())
		}
		p, err := env.Program(ast)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	matches, permits := program("matchConditions"), program("validations")
	for _, tc := range []struct {
		user, pod string
		allow     bool
	}{
		{"system:serviceaccount:os-framework:os-internal", "app-service-test", false},
		{"system:serviceaccount:os-framework:app-service-runtime", "app-service-test", true},
		{"system:serviceaccount:os-framework:app-service-runtime", "another-service", false},
		{"system:serviceaccount:os-framework:os-internal", "another-service", false},
		{"system:serviceaccount:user-space-bob:default", "app-service-test", false},
	} {
		for _, op := range []string{"CREATE", "UPDATE", "DELETE"} {
			input := map[string]any{"object": nil, "oldObject": nil, "request": map[string]any{
				"operation": op, "resource": map[string]any{"resource": "envoypatchpolicies"},
				"userInfo": map[string]any{"username": tc.user, "extra": map[string]any{"authentication.kubernetes.io/pod-name": []any{tc.pod}}},
			}}
			for _, check := range []struct {
				p    cel.Program
				want bool
			}{{matches, true}, {permits, tc.allow}} {
				value, _, err := check.p.Eval(input)
				if err != nil || value.Value() != check.want {
					t.Fatalf("%s from %s/%s: got %v, want %v: %v", op, tc.user, tc.pod, value, check.want, err)
				}
			}
		}
	}
}
