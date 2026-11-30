package controllers

import (
	"context"
	"testing"

	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMarketTenantEnrollmentPreservesLegacyAndRevokesManagedPolicies(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{iamv1alpha2.AddToScheme, networkingv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "bob", UID: "bob-uid",
		Annotations: map[string]string{"bytetrade.io/wizard-status": "completed"}}}
	user.Status.State = "Created"
	server := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": marketServerGVK.GroupVersion().String(), "kind": marketServerGVK.Kind,
		"metadata": map[string]any{"name": marketServer, "namespace": marketNamespace, "uid": "server-uid"},
		"spec": map[string]any{
			"podSelector": map[string]any{"matchLabels": map[string]any{"app": "appstore", marketMeshLabel: "required"}},
			"port":        int64(8080), "proxyProtocol": "HTTP/1", "accessPolicy": "deny",
		},
	}}
	legacy := marketTenantResources("alice")[0]
	legacy.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "Helm"})
	legacy.SetAnnotations(map[string]string{"meta.helm.sh/release-namespace": marketNamespace})
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user, server, legacy).Build()
	r := &MarketTenantReconciler{Client: c, Reader: c}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(user)}
	reconcile := func() {
		t.Helper()
		if _, err := r.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	resources := marketTenantResources(user.Name)
	find := func(desired *unstructured.Unstructured, want bool) *unstructured.Unstructured {
		t.Helper()
		got := &unstructured.Unstructured{}
		got.SetGroupVersionKind(desired.GroupVersionKind())
		err := c.Get(ctx, client.ObjectKeyFromObject(desired), got)
		if want && err != nil || !want && !apierrors.IsNotFound(err) {
			t.Fatalf("get %s/%s: %v, want present=%t", desired.GetKind(), desired.GetName(), err, want)
		}
		return got
	}
	reconcile()
	for _, desired := range resources {
		if desired.GetKind() == "NetworkPolicy" {
			find(desired, false)
			continue
		}
		got := find(desired, true)
		if !metav1.IsControlledBy(got, user) || got.GetLabels()[marketTenantKey] != user.Name {
			t.Fatalf("Market resource is not tied to the User UID: %v", got.Object)
		}
	}
	identity := find(resources[1], true)
	refs, _, _ := unstructured.NestedSlice(identity.Object, "spec", "identityRefs")
	ref := refs[0].(map[string]any)
	if len(refs) != 1 || ref["name"] != "bytetrade-sys-ops" || ref["namespace"] != "user-system-bob" {
		t.Fatalf("unexpected provider caller identities: %v", refs)
	}
	route := find(resources[0], true)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	match := rules[0].(map[string]any)["matches"].([]any)[0].(map[string]any)
	if match["headers"].([]any)[0].(map[string]any)["value"] != "bob" ||
		match["path"].(map[string]any)["value"] != "/app-store/api/v2" {
		t.Fatalf("provider route missing its tenant or API scope: %v", match)
	}
	ingress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "market-backend-mtls-ingress", Namespace: marketNamespace},
		Spec:       networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "appstore", marketMeshLabel: "required"}}},
	}
	if err := c.Create(ctx, ingress); err != nil {
		t.Fatal(err)
	}
	reconcile()
	find(resources[len(resources)-1], true)
	find(legacy, true)
	user.Annotations["bytetrade.io/wizard-status"] = "pending"
	if err := c.Update(ctx, user); err != nil {
		t.Fatal(err)
	}
	reconcile()
	for _, desired := range resources {
		find(desired, false)
	}
	find(legacy, true)
}
