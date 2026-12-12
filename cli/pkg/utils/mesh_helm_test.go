package utils

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/yaml"
)

func TestMeshHelmPreservesCompatibleExternalOwners(t *testing.T) {
	const manifest = `---
apiVersion: v1
kind: Namespace
metadata:
  name: os-app-access
  labels:
    app.kubernetes.io/managed-by: app-gateway
    traffic.olares.io/group: mesh
---
apiVersion: policy.linkerd.io/v1alpha1
kind: AuthorizationPolicy
metadata:
  name: market-progress
spec:
  targetRef:
    kind: HTTPRoute
    name: market-progress
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: app-service
`
	policy := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"targetRef": map[string]any{"kind": "HTTPRoute", "name": "market-progress"}},
	}}
	namespace := &unstructured.Unstructured{}
	namespace.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "app-gateway", "traffic.olares.io/group": "mesh"})

	r := &meshOwnershipRenderer{
		release: "os-framework", namespace: "os-framework", previous: map[meshResourceKey]schema.GroupVersionKind{},
		namespaceFor: func(gvk schema.GroupVersionKind) (bool, error) { return gvk.Group != "", nil },
		lookup: func(_ schema.GroupVersionKind, key meshResourceKey) (*unstructured.Unstructured, error) {
			switch key.name {
			case "os-app-access":
				if key.namespace != "" {
					t.Fatal(key)
				}
				return namespace, nil
			case "market-progress":
				if key.namespace != "os-framework" {
					t.Fatal(key)
				}
				return policy, nil
			default:
				t.Fatal(key)
				return nil, nil
			}
		},
	}
	// Exercise the production decision contract for mesh resources. The Helm
	// client itself may read only the ordinary Namespace in this fixture.
	r.policyReview = func(q observation.Review) (string, error) {
		live, err := r.lookup(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: q.Kind}, meshResourceKey{namespace: q.Namespace, name: q.Name, kind: q.Kind})
		if apierrors.IsNotFound(err) {
			return "missing", nil
		}
		if err != nil {
			return "", err
		}
		current := live.DeepCopy()
		current.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: q.Kind})
		current.SetName(q.Name)
		current.SetNamespace(q.Namespace)
		return q.Evaluate(t.Context(), fake.NewSimpleDynamicClient(runtime.NewScheme(), current))
	}
	policy.SetLabels(map[string]string{catalog.OwnerLabel: catalog.Owner})
	run := func() (string, error) {
		out, err := r.Run(bytes.NewBufferString(manifest))
		if err != nil {
			return "", err
		}
		return out.String(), nil
	}
	output, err := run()
	if err != nil || strings.Contains(output, "os-app-access") || strings.Contains(output, "market-progress") ||
		!strings.Contains(output, "kind: Deployment") {
		t.Fatalf("unexpected ownership-preserving manifest: %q, %v", output, err)
	}
	key := meshResourceKey{group: "policy.linkerd.io", kind: "AuthorizationPolicy", namespace: r.namespace, name: "market-progress", mesh: true}
	r.previous[key] = schema.GroupVersionKind{Group: key.group, Version: "v1alpha1", Kind: key.kind}
	if _, err := run(); err == nil {
		t.Fatal("suppressed a previously tracked policy without the keep annotation and verified adoption")
	}
	delete(r.previous, key)

	policy.Object["spec"] = map[string]any{}
	if _, err := run(); err == nil {
		t.Fatalf("external policy drift accepted: %v", err)
	}
	policy.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "Helm"})
	policy.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"})
	output, err = run()
	if err == nil || strings.Contains(output, "market-progress") {
		t.Fatalf("Helm rendered an unadopted policy: %q %v", output, err)
	}

	if _, err := r.render(bytes.NewBufferString(manifest), true); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "ownership changed") {
		t.Fatalf("previously tracked external object was safe to delete: %v", err)
	}
	// Isolate the Namespace ownership check from map iteration over both objects.
	oldPolicy := r.previous[key]
	delete(r.previous, key)
	if _, err := r.Run(&bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "ownership changed") {
		t.Fatalf("omitting a previously tracked object would delete the current owner's resource: %v", err)
	}
	r.previous[key] = oldPolicy
	r.lookup = func(gvk schema.GroupVersionKind, key meshResourceKey) (*unstructured.Unstructured, error) {
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: gvk.Group, Resource: gvk.Kind}, key.name)
	}
	output, err = run()
	if err == nil || strings.Contains(output, "market-progress") {
		t.Fatalf("missing controller policy reached Helm: %q %v", output, err)
	}
	unavailable := errors.New("apiserver unavailable")
	r.lookup = func(schema.GroupVersionKind, meshResourceKey) (*unstructured.Unstructured, error) {
		return nil, unavailable
	}
	if _, err := run(); !errors.Is(err, unavailable) {
		t.Fatalf("read failure did not stop upgrade: %v", err)
	}
}

type webhookCAClient struct{ client dynamic.Interface }

func (p webhookCAClient) GetClientFor(apiVersion, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return nil, false, err
	}
	return p.client.Resource(gv.WithResource(strings.ToLower(kind) + "s")), false, nil
}

func TestLinkerdWebhookChartRetainsLiveCAForSameService(t *testing.T) {
	const file = "templates/linkerd-webhook-certgen.yaml"
	source, err := os.ReadFile("../../../framework/app-gateway/.olares/config/cluster/deploy/linkerd-webhook-certgen.yaml")
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "mesh"}, Templates: []*chart.File{{Name: file, Data: source}}}
	webhook := func(kind, service, namespace string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "admissionregistration.k8s.io/v1", "kind": kind,
			"metadata": map[string]any{"name": service + "-webhook-config"},
			"webhooks": []any{map[string]any{"name": service + ".linkerd.io", "clientConfig": map[string]any{
				"service": map[string]any{"name": service, "namespace": namespace}, "caBundle": "dGVzdC1jYQ==",
			}}},
		}}
	}
	provider := webhookCAClient{fake.NewSimpleDynamicClient(runtime.NewScheme(),
		webhook("MutatingWebhookConfiguration", "linkerd-proxy-injector", "os-mesh"),
		webhook("ValidatingWebhookConfiguration", "linkerd-policy-validator", "foreign"))}
	rendered, err := engine.RenderWithClientProvider(ch, nil, provider)
	require.NoError(t, err)
	text := rendered["mesh/"+file]
	if strings.Count(text, "caBundle: \"dGVzdC1jYQ==\"") != 1 || strings.Count(text, "caBundle: \"Cg==\"") != 2 {
		t.Fatal("expected only the matching live webhook CA to be retained")
	}
}

func TestMeshOwnershipContractIgnoresOnlyKnownDefaults(t *testing.T) {
	policy := meshResourceKey{kind: "ValidatingAdmissionPolicy", name: "representative"}
	wanted := map[string]any{"matchConstraints": map[string]any{"resourceRules": []any{map[string]any{"scope": "Namespaced"}}}}
	live := cloneMeshSpec(wanted)
	constraints := live["matchConstraints"].(map[string]any)
	constraints["matchPolicy"] = "Equivalent"
	constraints["objectSelector"] = map[string]any{}
	constraints["namespaceSelector"] = map[string]any{}
	if !meshOwnershipContractMatches(policy, "spec", wanted, live, true) {
		t.Fatal("defaulted Kubernetes selectors blocked an otherwise equivalent policy")
	}
	constraints["objectSelector"] = map[string]any{"matchLabels": map[string]any{"custom": "scope"}}
	if meshOwnershipContractMatches(policy, "spec", wanted, live, true) {
		t.Fatal("accepted an existing admission policy with a different scope")
	}

	catalog := meshResourceKey{kind: "ValidatingWebhookConfiguration", name: "olares-app-access-catalog"}
	wantedHook := map[string]any{
		"name": "catalog.access.olares.io", "failurePolicy": "Fail",
		"clientConfig": map[string]any{"service": map[string]any{"name": "gateway", "namespace": "os-gateway"}},
	}
	liveHook := cloneMeshSpec(wantedHook)
	liveHook["clientConfig"].(map[string]any)["caBundle"] = "existing-certificate"
	if !meshOwnershipContractMatches(catalog, "webhooks", []any{wantedHook}, []any{liveHook}, true) {
		t.Fatal("controller-managed certificate prevented retaining the catalog webhook")
	}
	liveHook["failurePolicy"] = "Ignore"
	if meshOwnershipContractMatches(catalog, "webhooks", []any{wantedHook}, []any{liveHook}, true) {
		t.Fatal("an unavailable catalog webhook may not fail open")
	}
}

func TestMeshHelmTenantScopesDoNotCrossTenants(t *testing.T) {
	r := &meshOwnershipRenderer{namespace: "user-space-alice", release: "systemserver-alice"}
	for _, tc := range []struct {
		namespace, name string
		want            bool
	}{
		{"user-system-alice", "systemserver-nonce", true},
		{"user-system-bob", "systemserver-nonce", false},
		{"os-framework", "launcher-api-alice", true},
		{"os-framework", "launcher-api-bob", false},
		{"os-framework", "market-lifecycle-alice", false},
	} {
		key := meshResourceKey{group: "gateway.networking.k8s.io", kind: "HTTPRoute", namespace: tc.namespace, name: tc.name}
		if got := r.managedMeshResource(key); got != tc.want {
			t.Errorf("preflight scope for %s/%s = %v", tc.namespace, tc.name, got)
		}
	}
}

func TestMeshHelmKeepsInstalledNonceNetworkConstraint(t *testing.T) {
	key := meshResourceKey{kind: "AuthorizationPolicy", namespace: "user-system-alice", name: "systemserver-nonce"}
	identity := map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": "systemserver-nonce"}
	network := map[string]any{"group": "policy.linkerd.io", "kind": "NetworkAuthentication", "name": "systemserver-nonce-auth-pod"}
	want := map[string]any{"targetRef": map[string]any{"name": "systemserver-nonce"}, "requiredAuthenticationRefs": []any{identity}}
	live := cloneMeshSpec(want)
	live["requiredAuthenticationRefs"] = []any{identity, network}
	if !meshOwnershipContractMatches(key, "spec", want, live, false) {
		t.Fatal("the existing nonce network restriction should be retained")
	}
	live["requiredAuthenticationRefs"] = []any{network}
	if meshOwnershipContractMatches(key, "spec", want, live, false) {
		t.Fatal("the network restriction must never replace workload authentication")
	}
}

func TestFrameworkMeshPreservesUnenrolledLegacyAuthGuard(t *testing.T) {
	source, err := os.ReadFile("../../../framework/app-gateway/.olares/config/cluster/deploy/http-mesh-admission.yaml")
	require.NoError(t, err)
	// The repository can also contain the separately staged namespace
	// convergence feature. It precedes the Auth clause and must be retained.
	var policy unstructured.Unstructured
	first, _, _ := strings.Cut(string(source), "\n---")
	require.NoError(t, yaml.Unmarshal([]byte(first), &policy))
	spec := policy.Object["spec"].(map[string]any)
	live := cloneMeshSpec(spec)
	matches := live["matchConditions"].([]any)
	match := matches[0].(map[string]any)
	expr := match["expression"].(string)
	base, _, found := strings.Cut(expr, "\n|| (request.namespace == 'os-framework' &&")
	if !found {
		t.Fatal("missing strict Auth selector in candidate")
	}
	match["expression"] = base
	vars := live["variables"].([]any)
	live["variables"] = slices.DeleteFunc(vars, func(raw any) bool {
		v := raw.(map[string]any)
		if v["name"] == "inboundPolicy" {
			v["expression"] = strings.Replace(v["expression"].(string), " || variables.strictAuthBackend", "", 1)
		}
		return v["name"] == "strictAuthBackend"
	})
	live["validations"] = slices.DeleteFunc(live["validations"].([]any), func(raw any) bool {
		return raw.(map[string]any)["message"] == "Strict Authelia Pods require their registered workload identity and native proxy."
	})
	key := meshResourceKey{kind: "ValidatingAdmissionPolicy", name: policy.GetName()}
	if !meshOwnershipContractMatches(key, "spec", spec, live, false) {
		t.Fatal("the owner of the legacy guard should be retained while strict Auth is absent")
	}
	if meshOwnershipContractMatches(key, "spec", spec, live, true) {
		t.Fatal("strict Auth went ahead without its admission policy")
	}
	live["failurePolicy"] = "Ignore"
	if meshOwnershipContractMatches(key, "spec", spec, live, false) {
		t.Fatal("legacy compatibility removed an existing fail-closed check")
	}
}

func TestMeshHelmKeepsCatalogTargetUntilAdmissionSwitches(t *testing.T) {
	const manifest = `apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  name: olares-app-access-catalog
webhooks:
- name: catalog.access.olares.io
  failurePolicy: Fail
  clientConfig:
    service:
      name: app-admission
      namespace: os-framework
      port: 8433
      path: /app-service/v1/access/catalog/validate
`
	var live unstructured.Unstructured
	require.NoError(t, yaml.Unmarshal([]byte(strings.Replace(manifest, "name: app-admission", "name: app-service", 1)), &live))
	live.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "Helm"})
	live.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"})
	hooks, _, _ := unstructured.NestedSlice(live.Object, "webhooks")
	hook := hooks[0].(map[string]any)
	hook["clientConfig"].(map[string]any)["caBundle"] = "retained-ca"
	live.Object["webhooks"] = hooks
	r := &meshOwnershipRenderer{
		release: "os-framework", namespace: "os-framework",
		namespaceFor: func(schema.GroupVersionKind) (bool, error) { return false, nil },
		lookup: func(schema.GroupVersionKind, meshResourceKey) (*unstructured.Unstructured, error) {
			return live.DeepCopy(), nil
		},
	}
	for _, want := range []string{"app-service", "app-admission"} {
		out, err := r.Run(bytes.NewBufferString(manifest))
		require.NoError(t, err)
		var rendered unstructured.Unstructured
		require.NoError(t, yaml.Unmarshal(out.Bytes(), &rendered))
		result, _, _ := unstructured.NestedSlice(rendered.Object, "webhooks")
		got, _, _ := unstructured.NestedString(result[0].(map[string]any), "clientConfig", "service", "name")
		if got != want || bytes.Contains(out.Bytes(), []byte("retained-ca")) {
			t.Fatalf("unexpected Catalog target or Helm-owned CA: %s", out)
		}
		hook["clientConfig"].(map[string]any)["service"].(map[string]any)["name"] = "app-admission"
	}
}
