package controllers

import (
	"context"
	"testing"

	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMarketTenantEnrollmentReconcilesOwnedPolicies(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{iamv1alpha2.AddToScheme, networkingv1.AddToScheme, appsv1.AddToScheme} {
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
	legacy := marketTenantGrants("alice", false)[0]
	legacy.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "Helm"})
	legacy.SetAnnotations(map[string]string{"meta.helm.sh/release-namespace": marketNamespace})
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user, server, legacy).Build()
	r := &MarketTenantReconciler{Client: c, Reader: c, DirectAuth: true}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(user)}
	reconcile := func() {
		t.Helper()
		if _, err := r.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	resources := marketTenantGrants(user.Name, true)
	if len(resources) != 3 || resources[0].GetName() != "market-model-directory-bob" {
		t.Fatal("app-service must only enroll the shared provider directory")
	}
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
	if len(refs) != 1 || ref["name"] != "provider-sa" || ref["namespace"] != "os-framework" {
		t.Fatalf("unexpected provider caller identities: %v", refs)
	}
	route := find(resources[0], true)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	match := rules[0].(map[string]any)["matches"].([]any)[0].(map[string]any)
	if match["headers"].([]any)[0].(map[string]any)["value"] != "bob" ||
		match["path"].(map[string]any)["value"] != "/app-store/api/v2/llm-providers" || match["method"] != "GET" || match["path"].(map[string]any)["type"] != "Exact" {
		t.Fatalf("provider route missing its tenant or API scope: %v", match)
	}
	var policies networkingv1.NetworkPolicyList
	if err := c.List(ctx, &policies); err != nil || len(policies.Items) != 0 {
		t.Fatalf("Market tenant enrollment wrote a transport grant: %v", err)
	}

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

func TestMarketLifecyclePolicyRequiresStrictServerAndActivatedTenant(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{iamv1alpha2.AddToScheme, networkingv1.AddToScheme, appsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "bob", UID: "bob-uid",
		Annotations: map[string]string{"bytetrade.io/wizard-status": "completed"}}}
	user.Status.State = "Created"
	server := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": marketServerGVK.GroupVersion().String(), "kind": marketServerGVK.Kind,
		"metadata": map[string]any{"name": marketLifecycleServer, "namespace": marketNamespace, "uid": "api-server"},
		"spec": map[string]any{
			"podSelector": map[string]any{"matchLabels": map[string]any{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"}},
			"port":        int64(6755), "proxyProtocol": "HTTP/1", "accessPolicy": "deny",
		},
	}}
	progress := marketProgressRoute(user.Name)
	progress.SetLabels(nil)
	market := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "market-deployment", Namespace: marketNamespace, Generation: 2},
		Spec: appsv1.DeploymentSpec{Replicas: ptr.To[int32](1), Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{marketMeshLabel: "required"}, Annotations: map[string]string{
				"linkerd.io/inject": "enabled", "config.linkerd.io/proxy-enable-native-sidecar": "true",
				"config.linkerd.io/default-inbound-policy": "deny",
			}},
			Spec: corev1.PodSpec{ServiceAccountName: "market-sa"},
		}},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user, progress, market).Build()
	r := &MarketTenantReconciler{Client: c, Reader: c}
	get := func(desired *unstructured.Unstructured, exists bool) *unstructured.Unstructured {
		t.Helper()
		got := &unstructured.Unstructured{}
		got.SetGroupVersionKind(desired.GroupVersionKind())
		err := c.Get(ctx, client.ObjectKeyFromObject(desired), got)
		if exists && err != nil || !exists && !apierrors.IsNotFound(err) {
			t.Fatalf("get %s %s: %v, want present=%v", desired.GetKind(), desired.GetName(), err, exists)
		}
		return got
	}
	reconcile := func(enabled bool) {
		t.Helper()
		if err := r.reconcileMarketLifecycle(ctx, user, enabled); err != nil {
			t.Fatal(err)
		}
	}
	resources := marketLifecycleResources(user.Name)
	reconcile(true)
	get(resources[0], false)
	if err := c.Create(ctx, server); err != nil {
		t.Fatal(err)
	}
	reconcile(true)
	get(resources[0], false)
	market.Status = appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	if err := c.Status().Update(ctx, market); err != nil {
		t.Fatal(err)
	}
	reconcile(true)
	for _, desired := range resources {
		if got := get(desired, true); !metav1.IsControlledBy(got, user) {
			t.Fatalf("grant %s has no owner binding", got.GetName())
		}
	}
	for _, i := range []int{0, 3} {
		got := get(resources[i], true)
		rules, _, _ := unstructured.NestedSlice(got.Object, "spec", "rules")
		for _, value := range rules[0].(map[string]any)["matches"].([]any) {
			match := value.(map[string]any)
			header := match["headers"].([]any)[0].(map[string]any)
			if match["method"] != "POST" || header["name"] != "X-Bfl-User" || header["value"] != "bob" {
				t.Fatalf("write route scope: %v", match)
			}
		}
	}
	authn := get(resources[1], true)
	refs, _, _ := unstructured.NestedSlice(authn.Object, "spec", "identityRefs")
	if len(refs) != 1 || refs[0].(map[string]any)["name"] != "market-sa" {
		t.Fatalf("unexpected Market caller: %v", refs)
	}
	if got := get(progress, true); len(got.GetOwnerReferences()) != 0 {
		t.Fatal("controller took ownership of an existing progress route")
	}
	progress = get(progress, true)
	progress.Object["spec"] = marketProgressRoute("another-user").Object["spec"]
	if err := c.Update(ctx, progress); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileMarketLifecycle(ctx, user, true); err == nil {
		t.Fatal("granted access to a route with a different tenant match")
	}
	for _, policy := range marketProgressAccess(user.Name) {
		get(policy, false)
	}
	// The regular reconciliation must revoke grants even if the Market backend
	// is temporarily missing while the account is being deactivated.
	user.Annotations["bytetrade.io/wizard-status"] = "pending"
	if err := c.Update(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(user)}); err != nil {
		t.Fatal(err)
	}
	for _, desired := range resources {
		get(desired, false)
	}
	get(progress, true)
}
