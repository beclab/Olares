package controllers

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestTenantAppServiceIngressReconcilesTransportWithoutActivation(t *testing.T) {
	const tenant = "alice"
	ctx := t.Context()
	ns := appServiceTenantNamespace(tenant, "first-namespace")
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: tenant, UID: "alice-user"}}
	server := testStrictAppServiceServer()
	c := tenantAppServiceTestClient(t, ns, server, user)
	logger := logr.Discard()
	r := &NetworkPolicyReconciler{Client: c, ReadinessReader: c, Logger: &logger}
	key := client.ObjectKey{Namespace: appServiceNamespace, Name: security.TenantSystemServerAppServiceIngressName(tenant)}
	var policy netv1.NetworkPolicy
	reconcile := func() {
		t.Helper()
		if _, err := r.reconcileTenantAppServiceIngress(ctx, ns.Name); err != nil {
			t.Fatal(err)
		}
	}
	check := func(uid types.UID) {
		t.Helper()
		if err := c.Get(ctx, key, &policy); err != nil {
			t.Fatal(err)
		}
		if !security.HasSystemServerAppServiceIngressForTenant(&policy, tenant, uid) {
			t.Fatalf("missing exact transport for %s with namespace UID %s", tenant, uid)
		}
	}
	absent := func() {
		t.Helper()
		if err := c.Get(ctx, key, &policy); !apierrors.IsNotFound(err) {
			t.Fatalf("expected no tenant ingress, got %v", err)
		}
	}

	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(ns)}); err != nil {
		t.Fatal(err)
	}
	check(ns.UID)
	version := policy.ResourceVersion
	reconcile()
	check(ns.UID)
	if policy.ResourceVersion != version {
		t.Fatal("an unchanged rule was rewritten")
	}
	policy.Spec.Ingress[0].From = nil
	if err := c.Update(ctx, &policy); err != nil {
		t.Fatal(err)
	}
	r = &NetworkPolicyReconciler{Client: c}
	reconcile()
	check(ns.UID)

	if err := unstructured.SetNestedField(server.Object, "audit", "spec", "accessPolicy"); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, server); err != nil {
		t.Fatal(err)
	}
	reconcile()
	absent()
	if err := unstructured.SetNestedField(server.Object, "deny", "spec", "accessPolicy"); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, server); err != nil {
		t.Fatal(err)
	}
	reconcile()
	check(ns.UID)

	if err := c.Delete(ctx, ns); err != nil {
		t.Fatal(err)
	}
	ns = appServiceTenantNamespace(tenant, "recreated-namespace")
	if err := c.Create(ctx, ns); err != nil {
		t.Fatal(err)
	}
	reconcile()
	absent()
	reconcile()
	check(ns.UID)
	if err := c.Delete(ctx, user); err != nil {
		t.Fatal(err)
	}
	reconcile()
	absent()
}

func TestTenantAppServiceIngressHonorsHelmBootstrapAndRejectsCollisions(t *testing.T) {
	const tenant = "alice"
	ctx := t.Context()
	ns := appServiceTenantNamespace(tenant, "first-namespace")
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: tenant, UID: "alice-user"}}
	dynamic := security.TenantSystemServerAppServiceIngress(tenant, ns)
	helm := dynamic.DeepCopy()
	helm.Name = security.SystemServerAppServiceIngressName
	helm.Labels = nil
	helm.OwnerReferences = nil
	helm.Annotations = map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"}
	delete(helm.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels, security.NamespaceTypeLabel)
	delete(helm.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels, security.NamespaceOwnerLabel)
	c := tenantAppServiceTestClient(t, ns, user, testStrictAppServiceServer(), helm, &dynamic)
	r := &NetworkPolicyReconciler{Client: c}
	if _, err := r.reconcileTenantAppServiceIngress(ctx, ns.Name); err != nil {
		t.Fatal(err)
	}
	var current netv1.NetworkPolicy
	if err := c.Get(ctx, client.ObjectKeyFromObject(&dynamic), &current); !apierrors.IsNotFound(err) {
		t.Fatalf("an exact Helm grant should supersede the dynamic grant, got %v", err)
	}
	if err := c.Delete(ctx, helm); err != nil {
		t.Fatal(err)
	}
	foreign := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: dynamic.Name, Namespace: appServiceNamespace}}
	if err := c.Create(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reconcileTenantAppServiceIngress(ctx, ns.Name); err == nil {
		t.Fatal("adopted the other writer's policy")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(foreign), &current); err != nil || current.ResourceVersion != foreign.ResourceVersion {
		t.Fatalf("modified the other writer's policy: %v", err)
	}
}

func TestTenantAppServiceIngressPolicyWatchQueuesTheSourceNamespace(t *testing.T) {
	ns := appServiceTenantNamespace("alice", "alice-namespace")
	policy := security.TenantSystemServerAppServiceIngress("alice", ns)
	// Policy updates that remove ownership labels still need source reconciliation.
	policy.Labels = nil
	want := []ctrl.Request{{NamespacedName: client.ObjectKey{Name: appServiceNamespace}}, {NamespacedName: client.ObjectKey{Name: ns.Name}}}
	if got := networkPolicyReconcileRequests(&policy); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("unexpected work queue: %v", got)
	}
	if got := tenantAppServiceIngressRequest("foreign/namespace"); len(got) != 0 {
		t.Fatalf("invalid tenant was enqueued: %v", got)
	}
}

func appServiceTenantNamespace(tenant string, uid types.UID) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: userSystemPrefix + tenant, UID: uid, Labels: map[string]string{
		security.NamespaceTypeLabel: security.Internal, security.NamespaceOwnerLabel: tenant,
	}}}
}

func testStrictAppServiceServer() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "policy.linkerd.io/v1beta3", "kind": "Server",
		"metadata": map[string]any{"name": "app-service-api", "namespace": appServiceNamespace},
		"spec": map[string]any{
			"port": int64(6755), "accessPolicy": "deny", "proxyProtocol": "HTTP/1",
			"podSelector": map[string]any{"matchLabels": map[string]any{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"}},
		},
	}}
}

func tenantAppServiceTestClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, netv1.AddToScheme, iamv1alpha2.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}
