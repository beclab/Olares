package main

import (
	"context"
	"strings"
	"testing"
	"time"

	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Exercise the production CRD, admission policies, restricted status writer,
// and crash-safe publication on a real API server with installed, reviewed instances.
func verifyDefaultApprovals(t *testing.T, ctx context.Context, cfg *rest.Config, c client.Client) {
	t.Helper()
	gv := schema.GroupVersion{Group: "access.olares.io", Version: "v1alpha1"}
	newCR := func(kind, name string, spec map[string]any) *unstructured.Unstructured {
		o := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
		o.SetGroupVersionKind(gv.WithKind(kind))
		o.SetNamespace("os-app-access")
		o.SetName(name)
		return o
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	create := func(o client.Object) {
		t.Helper()
		if err := c.Create(ctx, o); err != nil {
			t.Fatalf("create %s: %v", o.GetName(), err)
		}
	}
	ref := func(o client.Object) map[string]any {
		return map[string]any{"name": o.GetName(), "uid": string(o.GetUID())}
	}
	release := func(name string) map[string]any {
		return map[string]any{"applicationId": name, "publisherId": "fixture", "version": "1.0", "artifactDigest": digest}
	}
	type endpoint struct {
		namespace *core.Namespace
		app       *app.Application
	}
	// The production admission policy binds registration to the installer's Pod.
	// Use a real pod-bound token from this temporary API server.
	const installNS = "os-framework"
	sa := &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "os-internal", Namespace: installNS}}
	if err := c.Create(ctx, sa); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
	role := &rbac.ClusterRole{ObjectMeta: meta.ObjectMeta{Name: "fixture-app-registration"}, Rules: []rbac.PolicyRule{{APIGroups: []string{"app.bytetrade.io"}, Resources: []string{"applications"}, Verbs: []string{"create"}}}}
	create(role)
	create(&rbac.ClusterRoleBinding{ObjectMeta: meta.ObjectMeta{Name: role.Name}, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role.Name}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: sa.Name, Namespace: installNS}}})
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "app-service-fixture", Namespace: installNS}, Spec: core.PodSpec{ServiceAccountName: sa.Name, Containers: []core.Container{{Name: "fixture", Image: "fixture"}}}}
	create(pod)
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	token, err := kube.CoreV1().ServiceAccounts(installNS).CreateToken(ctx, sa.Name, &auth.TokenRequest{Spec: auth.TokenRequestSpec{BoundObjectRef: &auth.BoundObjectReference{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}}}, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	podConfig := rest.AnonymousClientConfig(cfg)
	podConfig.BearerToken = token.Status.Token
	installer, err := client.New(podConfig, client.Options{Scheme: c.Scheme()})
	if err != nil {
		t.Fatal(err)
	}
	providers := map[string]endpoint{}
	for _, instance := range [][2]string{{"fixture-caller", "alice"}, {"fixture-provider", "alice"}, {"fixture-provider", "bob"}} {
		name, owner := instance[0], instance[1]
		ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name + "-" + owner}}
		create(ns)
		create(&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns.Name}})
		d := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns.Name}, Spec: apps.DeploymentSpec{Selector: &meta.LabelSelector{MatchLabels: map[string]string{"app": name}}, Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: map[string]string{"app": name}}, Spec: core.PodSpec{ServiceAccountName: name, Containers: []core.Container{{Name: "web", Image: "fixture", Ports: []core.ContainerPort{{Name: "http", ContainerPort: 8080}}}}}}}}
		create(d)
		a := &app.Application{ObjectMeta: meta.ObjectMeta{Name: ns.Name + "-" + name, Annotations: map[string]string{"access.olares.io/artifact-digest": digest, "access.olares.io/publisher-id": "fixture", "access.olares.io/release-version": "1.0"}}, Spec: app.ApplicationSpec{Name: name, Appid: name, Owner: owner, Namespace: ns.Name, DeploymentName: name}}
		if err := c.Create(ctx, a.DeepCopy()); !apierrors.IsForbidden(err) && !apierrors.IsInvalid(err) {
			t.Fatalf("registered instance outside the installer: %v", err)
		}
		if err := installer.Create(ctx, a); err != nil {
			t.Fatalf("installer registration: %v", err)
		}
		if name == "fixture-provider" {
			providers[owner] = endpoint{ns, a}
			create(&core.Service{ObjectMeta: meta.ObjectMeta{Name: "backend", Namespace: ns.Name}, Spec: core.ServiceSpec{Selector: map[string]string{"app": name}, Ports: []core.ServicePort{{Name: "http", Port: 8080}}}})
		}
	}

	cap := func(id string) map[string]any {
		return map[string]any{"id": id, "serviceKey": "backend", "portName": "http", "protocol": "HTTP", "rules": []any{map[string]any{"method": "GET", "path": "/read"}}}
	}
	privileged := cap("platform")
	privileged["approval"] = "PlatformReview"
	caps := newCR("AppCapabilitySet", "fixture-provider", map[string]any{"release": release("fixture-provider"), "reviewRef": "fixture-review", "capabilities": []any{cap("read"), privileged}})
	create(caps)
	profile := func(owner string) map[string]any {
		return map[string]any{"ownership": "User", "ownerUserId": owner, "workloadClass": "Application"}
	}
	request := func(name, relation, capability, owner string) *unstructured.Unstructured {
		scope := map[string]any{"sourceProfile": profile("alice"), "targetProfile": profile(owner), "relation": relation, "delivery": "Direct", "userContext": "WorkloadOnly"}
		o := newCR("AppAccessRequest", name, map[string]any{"requesterUserId": "alice", "installTransactionId": name, "sourceRelease": release("fixture-caller"), "requestDigest": digest, "required": true, "purpose": "fixture read", "expiresAt": time.Now().UTC().Add(time.Hour).Format(time.RFC3339), "target": map[string]any{"capabilityId": capability, "instanceRef": ref(providers[owner].app), "namespaceRef": ref(providers[owner].namespace), "capabilitySetRef": ref(caps)}, "accessScope": scope})
		create(o)
		return o
	}
	foreign := request("foreign-request", "CrossTenant", "read", "bob")
	privilegedReq := request("privileged-request", "SameUser", "platform", "alice")
	req := request("approved-request", "SameUser", "read", "alice")
	policy := newCR("AppAccessPolicy", "request-"+string(req.GetUID()), nil)
	if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 40*time.Second, true, func(ctx context.Context) (bool, error) {
		if err := c.Get(ctx, client.ObjectKeyFromObject(policy), policy); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		return true, nil
	}); err != nil {
		t.Fatalf("default grant not published: %v", err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(req), req); err != nil {
		t.Fatal(err)
	}
	mode, _, _ := unstructured.NestedString(req.Object, "status", "decision", "approvalMode")
	approved, _, _ := unstructured.NestedString(req.Object, "status", "decision", "intentDigest")
	bound, _, _ := unstructured.NestedString(policy.Object, "spec", "binding", "defaultApprovalDigest")
	if mode != "SameTenantDefault" || len(bound) != 71 || bound != approved {
		t.Fatal("default approval lacks matching decision evidence")
	}
	for _, p := range []*unstructured.Unstructured{foreign, privilegedReq} {
		if err := c.Get(ctx, client.ObjectKeyFromObject(p), p); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := unstructured.NestedMap(p.Object, "status", "decision"); found {
			t.Fatalf("%s did not remain pending", p.GetName())
		}
	}
}
