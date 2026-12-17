package access

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	kt "k8s.io/client-go/testing"
)

func pendingApplication(t *testing.T) (Application, time.Time) {
	app, _, now := applicationFixture(t)
	delete(app.Request.Object, "status")
	app.Request.SetResourceVersion("1")
	restrictRead(t, app.Set, []any{map[string]any{"type": "AppInstance", "namespace": app.Source.Namespace, "application": app.Source.Application, "serviceAccount": app.Source.Account}})
	return app, now
}

func TestAutomaticRequestLifecycle(t *testing.T) {
	app, now := pendingApplication(t)
	decision, err := app.automatic("approver", now)
	require.NoError(t, err)
	require.Equal(t, "Approved", decision["outcome"])
	require.Equal(t, "auto-req", decision["receiptRef"])
	require.NoError(t, unstructured.SetNestedMap(app.Request.Object, decision, "status", "decision"))
	dc := fake.NewSimpleDynamicClient(runtime.NewScheme(), app.Request)
	count := 0
	dc.PrependReactor("create", "appaccesspolicies", func(action kt.Action) (bool, runtime.Object, error) {
		count++
		p := action.(kt.CreateAction).GetObject().(*unstructured.Unstructured)
		p.SetUID(types.UID("policy"))
		return false, nil, nil
	})
	r := Registry{Dynamic: dc}
	require.NoError(t, r.issue(t.Context(), app, "approver", now))
	req, err := r.Read(t.Context(), "appaccessrequests", app.Request.GetName())
	require.NoError(t, err)
	app.Request = req
	issuance, err := Issued(req)
	require.NoError(t, err)
	policy, err := r.Read(t.Context(), "appaccesspolicies", "request-req")
	require.NoError(t, err)
	matches, err := app.InstanceScope(policy, issuance, "approver", now)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, "/app-service/v1/systemenvs", matches[0].Path)
	require.NoError(t, r.issue(t.Context(), app, "approver", now))
	require.Equal(t, 1, count)
	for _, change := range []string{"withdraw", "replace", "expire", "revoke"} {
		t.Run(change, func(t *testing.T) {
			next := app
			next.Request = app.Request.DeepCopy()
			check := now
			p := policy.DeepCopy()
			switch change {
			case "withdraw":
				require.NoError(t, unstructured.SetNestedField(next.Request.Object, "Withdrawn", "status", "decision", "outcome"))
			case "replace":
				next.Source.AccountUID = "new"
			case "expire":
				check = now.Add(24 * time.Hour)
			case "revoke":
				require.NoError(t, unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"))
			}
			_, err := next.InstanceScope(p, issuance, "approver", check)
			require.Error(t, err)
			value, err := next.automatic("approver", check)
			require.NoError(t, err)
			require.Nil(t, value)
		})
	}
}

func TestDecisionIsNeverInferredFromRequestMetadata(t *testing.T) {
	app, now := pendingApplication(t)
	for _, decision := range []string{"Denied", "Withdrawn", "Approved"} {
		req := app.Request.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(req.Object, decision, "status", "decision", "outcome"))
		next := app
		next.Request = req
		got, err := next.automatic("approver", now)
		require.NoError(t, err)
		require.Nil(t, got)
	}
	got, err := app.automatic("approver", now.Add(24*time.Hour))
	require.NoError(t, err)
	require.Nil(t, got)
	app.Request.SetAnnotations(map[string]string{AccountKey: "recreated"})
	_, err = app.automatic("approver", now)
	require.Error(t, err)
	app.Request.SetAnnotations(map[string]string{ApprovalModeKey: "automatic"})
	app.Set = desktopRelease(t).Set
	got, err = app.automatic("approver", now)
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestReservedRequestDoesNotMintAnotherPolicy(t *testing.T) {
	app, now := pendingApplication(t)
	decision, err := app.automatic("approver", now)
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedMap(app.Request.Object, decision, "status", "decision"))
	require.NoError(t, unstructured.SetNestedField(app.Request.Object, "Reserved", "status", "issuance", "phase"))
	dc := fake.NewSimpleDynamicClient(runtime.NewScheme(), app.Request)
	r := Registry{Dynamic: dc}
	require.Error(t, r.issue(t.Context(), app, "approver", now))
	for _, a := range dc.Actions() {
		require.NotEqual(t, "create", a.GetVerb())
	}
	proof, err := Issued(app.Request)
	require.Error(t, err)
	require.Empty(t, proof.PolicyUID)
	resolved, err := app.Issue(Receipt{Reference: "auto-req"}, "approver", now, nil)
	require.Error(t, err)
	require.Nil(t, resolved)
	_, err = r.resource("appaccessrequests").Get(t.Context(), app.Request.GetName(), metav1.GetOptions{})
	require.NoError(t, err)
}
