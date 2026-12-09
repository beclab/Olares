package access

import (
	"context"
	"strings"
	"testing"
	"time"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRegisterAndRevokeReviewedInstance(t *testing.T) {
	ctx := context.Background()
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).Build()
	appGVK := schema.GroupVersionKind{Group: "app.bytetrade.io", Version: "v1alpha1", Kind: "Application"}
	digest := "sha256:" + strings.Repeat("a", 64)
	put := func(gvk schema.GroupVersionKind, ns, name string, spec map[string]any) *unstructured.Unstructured {
		t.Helper()
		u := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
		u.SetGroupVersionKind(gvk)
		u.SetName(name)
		u.SetNamespace(ns)
		u.SetUID(types.UID(name + "-uid"))
		if err := c.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	for _, name := range []string{"caller", "provider"} {
		ns := name + "-alice"
		put(appGVK, "", appv1.AppResourceName(name, ns), map[string]any{"name": name, "namespace": ns, "owner": "alice", "deployment": name, "appid": name})
		put(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, ns, name, map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": name}},
			"template": map[string]any{"spec": map[string]any{"serviceAccountName": name, "containers": []any{map[string]any{"name": "main", "ports": []any{map[string]any{"name": "http", "containerPort": int64(8080)}}}}}},
		})
		if err := c.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, UID: types.UID(name + "-identity")}}); err != nil {
			t.Fatal(err)
		}

		review := map[string]any{"reviewRef": "approved-release", "release": map[string]any{"version": "1", "applicationId": name, "publisherId": "vendor", "artifactDigest": digest}}
		if name == "provider" {
			review["capabilities"] = []any{map[string]any{"id": "read", "serviceKey": "backend", "portName": "http", "protocol": "HTTP", "rules": []any{map[string]any{"method": "GET", "path": "/records"}}}}
		} else {
			review["callerOnly"] = true
			review["capabilities"] = []any{}
		}
		put(accessGVK("AppCapabilitySet"), PolicyNamespace, name, review)

		if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, UID: types.UID(ns + "-uid")}}); err != nil {
			t.Fatal(err)
		}
	}
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "backend", Namespace: "provider-alice", UID: "backend-service"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "provider"}, Ports: []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromInt32(8080), Protocol: corev1.ProtocolTCP}}}}
	if err := c.Create(ctx, svc); err != nil {
		t.Fatal(err)
	}
	req := []CapabilityRequest{{"provider", "provider-alice", "read"}}
	register := func() error {
		return RegisterRelease(ctx, c, "caller-alice", "caller", "alice", "caller", "1", digest, nil, req)
	}
	if err := register(); err == nil {
		t.Fatal("unregistered target was accepted")
	}
	rules, err := ManifestProviderRules([]string{"get"}, []string{"/records"})
	if err != nil {
		t.Fatal(err)
	}
	declare := func(rules []HTTPRule) error {
		return RegisterRelease(ctx, c, "provider-alice", "provider", "alice", "provider", "1", digest, []ProviderDeclaration{{"read", "backend", 80, rules}}, nil)
	}
	if err := declare([]HTTPRule{{"POST", "/records", "Exact"}}); err == nil {
		t.Fatal("unreviewed method registered")
	}
	if err := declare(rules); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := register(); err != nil {
			t.Fatal(err)
		}
	}
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(accessGVK("AppAccessRequestList"))
	if err := c.List(ctx, &list, client.InNamespace(PolicyNamespace)); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Object["status"] != nil || value(list.Items[0].Object, "spec", "target", "instanceRef", "name") != "provider-alice-provider" {
		t.Fatalf("expected one pending request for installed provider")
	}
	request := &list.Items[0]
	request.SetUID("persisted-request")
	if err := c.Update(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := issueInstallGrant(ctx, c, request); err != nil {
		t.Fatal(err)
	}
	var policies unstructured.UnstructuredList
	policies.SetGroupVersionKind(accessGVK("AppAccessPolicyList"))
	if err := c.List(ctx, &policies); err != nil || len(policies.Items) != 0 {
		t.Fatal("pending request produced an active policy", err)
	}
	request.Object["status"] = map[string]any{"decision": map[string]any{"outcome": "Approved", "receiptId": "receipt", "actorUserId": "alice", "intentDigest": value(request.Object, "spec", "requestDigest"), "intentDigestVersion": "v4", "decidedAt": time.Now().UTC().Format(time.RFC3339)}}
	if err := c.Update(ctx, request); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := issueInstallGrant(ctx, c, request); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.List(ctx, &policies); err != nil || len(policies.Items) != 1 || policies.Items[0].GetName() != "request-persisted-request" {
		t.Fatal("approved request did not produce one durable grant", err)
	}
	// Fake clients do not assign UIDs on create.
	policies.Items[0].SetUID("persisted-policy")
	if err := c.Update(ctx, &policies.Items[0]); err != nil {
		t.Fatal(err)
	}
	app, err := installedApp(ctx, c, "provider-alice", "provider")
	if err != nil {
		t.Fatal(err)
	}
	ref := map[string]any{"name": app.GetName(), "uid": string(app.GetUID())}
	policy := put(accessGVK("AppAccessPolicy"), PolicyNamespace, "request-r1", map[string]any{"desiredState": "Active", "binding": map[string]any{
		"requestRef": map[string]any{"name": "first", "uid": "r1"}, "accessScope": map[string]any{"delivery": "Direct"},
		"target": map[string]any{"instanceRef": ref, "namespaceRef": map[string]any{"name": "provider-alice", "uid": "ns1"}, "workload": map[string]any{"name": "backend", "uid": "dep1"}, "service": map[string]any{"containerPort": int64(8080)}},
	}})
	b, err := readBinding(policy)
	if err != nil {
		t.Fatal(err)
	}
	projected := put(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "AuthorizationPolicy"}, "provider-alice", "grant", map[string]any{})
	projected.SetLabels(map[string]string{ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: projectionOwner(b.policy)})
	if err := c.Update(ctx, projected); err != nil {
		t.Fatal(err)
	}
	if _, err := RevokeRelease(ctx, c, "provider-alice", "provider", "bob"); err == nil {
		t.Fatal("accepted incorrect owner")
	}
	prepare := func(version, digest string) (bool, error) {
		return PrepareReleaseUpgrade(ctx, c, "provider-alice", "provider", "alice", "provider", version, digest)
	}
	if done, err := prepare("1", digest); !done || err != nil {
		t.Fatalf("same artifact changed grant: %v", err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(policy), policy); err != nil || value(policy.Object, "spec", "desiredState") != "Active" {
		t.Fatalf("existing approval lost: %v", err)
	}
	done, err := prepare("2", "")
	if err != nil || done {
		t.Fatalf("revocation complete while receiver still allows: done=%v err=%v", done, err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(policy), policy); err != nil || value(policy.Object, "spec", "desiredState") != "Revoked" {
		t.Fatal("grant was not marked revoked", err)
	}
	if done, err := prepare("2", ""); done || err != nil {
		t.Fatalf("retry skipped withdrawal after registration was removed: done=%t err=%v", done, err)
	}
	if err := c.Delete(ctx, projected); err != nil {
		t.Fatal(err)
	}
	if done, err := prepare("2", ""); err != nil || !done {
		t.Fatalf("revocation did not complete: %v", err)
	}
	if done, err := RevokeRelease(ctx, c, "provider-alice", "provider", "alice"); !done || err != nil {
		t.Fatalf("uninstall following completed withdrawal: done=%t err=%v", done, err)
	}
	if err := register(); err == nil {
		t.Fatal("withdrew registration but still accepting requests")
	}
}

func TestProviderRulesRequireExplicitMethodsAndPaths(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{"*", "/records"}, {"GET", "/records/*"}, {"GET", "/records?q"}, {"PUT", "records"},
	} {
		if _, err := ManifestProviderRules([]string{tc.method}, []string{tc.path}); err == nil {
			t.Errorf("accepted %s %s", tc.method, tc.path)
		}
	}
}
