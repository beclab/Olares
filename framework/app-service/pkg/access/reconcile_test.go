package access

import (
	"context"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/stretchr/testify/require"
)

func samplePolicy() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "access.olares.io/v1alpha1",
		"kind":       "AppAccessPolicy",
		"metadata":   map[string]any{"name": "p1", "namespace": "os-app-access"},
		"spec": map[string]any{
			"targetNamespace": "app-b",
			"desiredState":    "Active",
			"routeMode":       "Direct",
			"serverPort":      int64(8080),
			"sourceServiceAccount": map[string]any{
				"namespace": "app-a", "name": "sa",
			},
			"rules": []any{
				map[string]any{"method": "GET", "path": "/state", "pathType": "Exact"},
			},
		},
	}}
}

func TestReconcileAccessPolicyDisabledNoWrite(t *testing.T) {
	scheme := runtime.NewScheme()
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	require.NoError(t, ReconcileAccessPolicy(context.Background(), c, samplePolicy(), false))
}

func TestPolicyFromUnstructuredPrefersTargetNamespace(t *testing.T) {
	p, err := PolicyFromUnstructured(samplePolicy())
	require.NoError(t, err)
	if p.Namespace != "app-b" {
		t.Fatalf("namespace=%s", p.Namespace)
	}
	if p.ServerPort != 8080 || p.SourceSAName != "sa" {
		t.Fatalf("spec=%+v", p)
	}
}

func TestReconcileAccessPolicyKeepsListenerPolicyOnRevocation(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build()
	u := samplePolicy()
	p, err := PolicyFromUnstructured(u)
	require.NoError(t, err)
	require.NoError(t, reconcileProjectedPolicy(ctx, c, p))
	plan, err := CompilePolicy(p, true)
	require.NoError(t, err)
	objects, err := BuildLinkerdObjects(plan, p)
	require.NoError(t, err)
	p.DesiredState = DesiredRevoked
	for i := 0; i < 2; i++ {
		require.NoError(t, reconcileProjectedPolicy(ctx, c, p))
	}
	for _, d := range objects {
		got := &unstructured.Unstructured{}
		got.SetGroupVersionKind(d.GVK)
		err := c.Get(ctx, types.NamespacedName{Namespace: d.Namespace, Name: d.Name}, got)
		if d.GVK.Kind == "Server" {
			if err != nil {
				t.Fatalf("server deny guard disappeared: %v", err)
			}
		} else if !apierrors.IsNotFound(err) {
			t.Fatalf("%s retained after revoke: %v", d.GVK.Kind, err)
		}
	}
}
