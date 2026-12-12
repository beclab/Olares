package access

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func pendingFixture(t *testing.T) (client.Client, *unstructured.Unstructured) {
	t.Helper()
	ctx := t.Context()
	c, p := bindingFixture(t, RouteModeDirect, func(b *fake.ClientBuilder) {
		req := &unstructured.Unstructured{}
		req.SetGroupVersionKind(accessGVK("AppAccessRequest"))
		b.WithStatusSubresource(req)
	})
	require.NoError(t, c.Delete(ctx, p))
	req := mustObject(t, c, accessGVK("AppAccessRequest"), PolicyNamespace, "request")
	req.Object["status"] = map[string]any{}
	require.NoError(t, c.Status().Update(ctx, req))
	spec := req.Object["spec"].(map[string]any)
	spec["installTransactionId"] = "installation"
	spec["expiresAt"] = time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	require.NoError(t, c.Update(ctx, req))
	for _, name := range []string{"source", "target"} {
		app := mustObject(t, c, installedAppGVK, "", name)
		app.Object["spec"].(map[string]any)["deployment"] = name
		app.Object["spec"].(map[string]any)["name"] = name
		require.NoError(t, c.Update(ctx, app))
		var ns core.Namespace
		require.NoError(t, c.Get(ctx, client.ObjectKey{Name: name + "-ns"}, &ns))
		ns.Labels = map[string]string{constants.ApplicationNameLabel: name, constants.ApplicationInstallUserLabel: "alice"}
		require.NoError(t, c.Update(ctx, &ns))
	}
	return c, req
}

func TestDefaultApprovalLifecycle(t *testing.T) {
	c, req := pendingFixture(t)
	ctx := t.Context()
	var svc core.Service
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "target-ns", Name: "backend"}, &svc))
	svc.Spec.Ports[0].TargetPort = intstr.FromString("http")
	require.NoError(t, c.Update(ctx, &svc))
	require.NoError(t, SyncDefaultApprovals(ctx, c))
	req = mustObject(t, c, req.GroupVersionKind(), PolicyNamespace, req.GetName())
	decision := objectMap(req.Object, "status", "decision")
	if value(decision, "approvalMode") != sameTenantDefault || value(decision, "actorUserId") != "" {
		t.Fatalf("incorrect provenance: %v", decision)
	}
	p := mustObject(t, c, accessGVK("AppAccessPolicy"), PolicyNamespace, "request-"+string(req.GetUID()))
	if objectMap(p.Object, "spec", "binding", "consent") != nil {
		t.Fatal("automatic decision created user consent")
	}
	// The fake client does not allocate UIDs. Give the persisted grant its API identity.
	p.SetUID(types.UID("issued-grant"))
	require.NoError(t, c.Update(ctx, p))
	b, err := readBinding(p)
	require.NoError(t, err)
	require.NoError(t, b.resolve(ctx, c))
	binding := objectMap(p.Object, "spec", "binding")
	binding["target"].(map[string]any)["capabilityId"] = "other"
	if err := checkDefaultDecision(req.Object, binding); err == nil {
		t.Fatal("changed approval snapshot accepted")
	}
	require.NoError(t, unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"))
	require.NoError(t, c.Update(ctx, p))
	require.NoError(t, SyncDefaultApprovals(ctx, c))
	if got := mustObject(t, c, p.GroupVersionKind(), PolicyNamespace, p.GetName()); value(got.Object, "spec", "desiredState") != "Revoked" {
		t.Fatal("default approval reissued a revoked grant")
	}
	var ns core.Namespace
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: "source-ns"}, &ns))
	ns.Labels[constants.ApplicationInstallUserLabel] = "bob"
	require.NoError(t, c.Update(ctx, &ns))
	if err := b.resolve(ctx, c); err == nil {
		t.Fatal("accepted a namespace transferred to a different tenant")
	}
}

func TestDefaultApprovalKeepsIneligibleRequestsPending(t *testing.T) {
	for _, test := range []string{"cross-tenant", "platform", "system", "shared", "privileged-capability", "unreviewed", "release-mismatch", "expired", "replaced-target", "source-ambiguous", "reserved-namespace", "different-service", "missing-port", "wrong-service-account", "missing-workload"} {
		t.Run(test, func(t *testing.T) {
			c, req := pendingFixture(t)
			ctx := t.Context()
			spec := req.Object["spec"].(map[string]any)
			app := mustObject(t, c, installedAppGVK, "", "target")
			cat := mustObject(t, c, accessGVK("AppCapabilitySet"), PolicyNamespace, "catalog")
			switch test {
			case "cross-tenant":
				app.Object["spec"].(map[string]any)["owner"] = "bob"
			case "platform":
				spec["accessScope"].(map[string]any)["relation"] = "PlatformCapability"
			case "system":
				app.Object["spec"].(map[string]any)["isSysApp"] = true
			case "shared":
				app.SetLabels(map[string]string{constants.AppSharedLabel: constants.AppSharedTrue})
			case "privileged-capability":
				cat.Object["spec"].(map[string]any)["capabilities"].([]any)[0].(map[string]any)["approval"] = "PlatformReview"
			case "unreviewed":
				delete(cat.Object["spec"].(map[string]any), "reviewRef")
			case "release-mismatch":
				spec["sourceRelease"].(map[string]any)["version"] = "other"
			case "expired":
				spec["expiresAt"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
			case "replaced-target":
				spec["target"].(map[string]any)["namespaceRef"].(map[string]any)["uid"] = "replacement"
			case "source-ambiguous":
				src := mustObject(t, c, installedAppGVK, "", "source")
				src.SetName("clone")
				src.SetUID("clone")
				src.SetResourceVersion("")
				require.NoError(t, c.Create(ctx, src))
			case "reserved-namespace":
				app.Object["spec"].(map[string]any)["namespace"] = "os-protected"
			case "different-service":
				cat.Object["spec"].(map[string]any)["capabilities"].([]any)[0].(map[string]any)["serviceKey"] = "different"
			case "missing-port":
				cat.Object["spec"].(map[string]any)["capabilities"].([]any)[0].(map[string]any)["portName"] = "missing"
			case "wrong-service-account":
				a := &core.ServiceAccount{}
				require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "source-ns", Name: "caller"}, a))
				require.NoError(t, c.Delete(ctx, a))
			case "missing-workload":
				app.Object["spec"].(map[string]any)["deployment"] = "missing"
			}
			for _, o := range []*unstructured.Unstructured{req, app, cat} {
				require.NoError(t, c.Update(ctx, o))
			}
			_ = SyncDefaultApprovals(ctx, c)
			fresh := mustObject(t, c, req.GroupVersionKind(), PolicyNamespace, req.GetName())
			if objectMap(fresh.Object, "status", "decision") != nil {
				t.Fatal("ineligible request approved")
			}
			p := &unstructured.Unstructured{}
			p.SetGroupVersionKind(accessGVK("AppAccessPolicy"))
			if err := c.Get(ctx, client.ObjectKey{Namespace: PolicyNamespace, Name: "request-request-uid"}, p); !apierrors.IsNotFound(err) {
				t.Fatalf("grant exists: %v", err)
			}
		})
	}
}

func TestResumeAfterDefaultDecision(t *testing.T) {
	c, req := pendingFixture(t)
	ctx := context.Background()
	require.NoError(t, reconcileDefaultRequest(ctx, c, req))
	p := mustObject(t, c, accessGVK("AppAccessPolicy"), PolicyNamespace, "request-request-uid")
	binding := objectMap(p.Object, "spec", "binding")
	require.NoError(t, c.Delete(ctx, p))
	require.NoError(t, SyncDefaultApprovals(ctx, c))
	got := mustObject(t, c, p.GroupVersionKind(), PolicyNamespace, p.GetName())
	if !reflect.DeepEqual(binding, objectMap(got.Object, "spec", "binding")) {
		t.Fatal("recovered grant changed binding")
	}
}

func TestConcurrentReviewWinsOverStaleDefaultApproval(t *testing.T) {
	c, req := pendingFixture(t)
	ctx := t.Context()
	req = mustObject(t, c, req.GroupVersionKind(), PolicyNamespace, req.GetName()).DeepCopy()
	if decision := objectMap(req.Object, "status", "decision"); decision != nil {
		t.Fatalf("fixture is not pending: %v", decision)
	}
	human := req.DeepCopy()
	human.Object["status"] = map[string]any{"decision": map[string]any{"outcome": "Denied", "actorUserId": "alice", "decidedAt": time.Now().UTC().Format(time.RFC3339)}}
	require.NoError(t, c.Status().Update(ctx, human))
	if err := reconcileDefaultRequest(ctx, c, req); !apierrors.IsConflict(err) {
		fresh := mustObject(t, c, req.GroupVersionKind(), PolicyNamespace, req.GetName())
		t.Fatalf("expected optimistic conflict with human review, got %v; snapshots %s / %s / %s, final %v", err, req.GetResourceVersion(), human.GetResourceVersion(), fresh.GetResourceVersion(), objectMap(fresh.Object, "status", "decision"))
	}
	require.NoError(t, SyncDefaultApprovals(ctx, c))
	got := mustObject(t, c, req.GroupVersionKind(), PolicyNamespace, req.GetName())
	if value(got.Object, "status", "decision", "outcome") != "Denied" {
		t.Fatal("human decision changed")
	}
	grant := &unstructured.Unstructured{}
	grant.SetGroupVersionKind(accessGVK("AppAccessPolicy"))
	if err := c.Get(ctx, client.ObjectKey{Namespace: PolicyNamespace, Name: "request-request-uid"}, grant); !apierrors.IsNotFound(err) {
		t.Fatalf("published after denial: %v", err)
	}
}
