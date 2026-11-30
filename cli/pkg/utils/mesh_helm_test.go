package utils

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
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

	policy.Object["spec"] = map[string]any{}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "different spec") {
		t.Fatalf("external policy drift accepted: %v", err)
	}
	policy.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "Helm"})
	policy.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"})
	output, err = run()
	if err != nil || !strings.Contains(output, "market-progress") {
		t.Fatalf("same-release policy was not rendered: %q, %v", output, err)
	}

	if _, err := r.render(bytes.NewBufferString(manifest), true); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "ownership changed") {
		t.Fatalf("previously tracked external object was safe to delete: %v", err)
	}
	if _, err := r.Run(&bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "ownership changed") {
		t.Fatalf("omitting a previously tracked object would delete the current owner's resource: %v", err)
	}
	r.lookup = func(gvk schema.GroupVersionKind, key meshResourceKey) (*unstructured.Unstructured, error) {
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: gvk.Group, Resource: gvk.Kind}, key.name)
	}
	output, err = run()
	if err != nil || !strings.Contains(output, "os-app-access") || !strings.Contains(output, "market-progress") {
		t.Fatalf("fresh installation did not render missing resources: %q, %v", output, err)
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
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	text := rendered["mesh/"+file]
	if strings.Count(text, "caBundle: \"dGVzdC1jYQ==\"") != 1 || strings.Count(text, "caBundle: \"Cg==\"") != 2 {
		t.Fatal("expected only the matching live webhook CA to be retained")
	}
}
