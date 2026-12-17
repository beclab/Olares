package access

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func applicationFixture(t *testing.T) (Application, Receipt, time.Time) {
	t.Helper()
	var req unstructured.Unstructured
	require.NoError(t, req.UnmarshalJSON([]byte(`{
 "apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessRequest",
 "metadata":{"namespace":"os-app-access","name":"read","uid":"req"},
 "spec":{"source":{"namespace":"third","application":"reader","serviceAccount":"reader-sa"},
 "targetRef":"app-service-api-v1","capabilities":["read-system-envs"],"purpose":"import","expiresAt":"2026-12-16T00:00:00Z"},
 "status":{"decision":{"outcome":"Approved","receiptRef":"receipt-1"}}}`)))
	r, _ := receiverFixture()
	src := desktop("alice")
	src.Namespace, src.Application, src.Account = "third", "reader", "reader-sa"
	a := Application{Request: &req, Set: desktopRelease(t).Set, Source: src, Target: r}
	digest, err := a.Scope()
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(req.Object, "approver", "status", "decision", "approverUID"))
	require.NoError(t, unstructured.SetNestedField(req.Object, fmt.Sprintf("%x", digest), "status", "decision", "scopeDigest"))
	return a, Receipt{Reference: "receipt-1", ApproverUID: "approver", Scope: digest}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
}

func TestApprovalBindsResolvedIdentity(t *testing.T) {
	a, receipt, now := applicationFixture(t)
	require.True(t, a.Approved(receipt, "approver", now))
	require.False(t, a.Approved(receipt, "other", now))
	require.False(t, a.Approved(receipt, "approver", now.Add(24*time.Hour)))
	for _, change := range []func(*Application){
		func(a *Application) { a.Source.Owner = "bob" },
		func(a *Application) { a.Source.Account = "borrowed" },
		func(a *Application) { a.Source.AccountUID = "new" },
		func(a *Application) { a.Target.ServiceUID = "new" },
		func(a *Application) { a.Target.WorkloadUID = "new" },
		func(a *Application) { a.Request.SetUID("new") },
		func(a *Application) { a.Set.SetUID("new") },
		func(a *Application) {
			require.NoError(t, unstructured.SetNestedField(a.Request.Object, "other", "spec", "purpose"))
		},
		func(a *Application) {
			require.NoError(t, unstructured.SetNestedField(a.Request.Object, "2027-12-15T00:00:00Z", "spec", "expiresAt"))
		},
		func(a *Application) {
			require.NoError(t, unstructured.SetNestedField(a.Request.Object, "Withdrawn", "status", "decision", "outcome"))
		},
	} {
		a, _, _ := applicationFixture(t)
		change(&a)
		require.False(t, a.Approved(receipt, "approver", now))
	}
}
