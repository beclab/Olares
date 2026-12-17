package access

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestWriterReadPermissions(t *testing.T) {
	expected := map[string][]string{
		Approver: {"appcapabilitysets", "appaccessrequests"},
		Issuer:   {"appcapabilitysets", "appaccesspolicies", "appaccessrequests"},
	}
	for _, role := range WriterRoles() {
		for _, rule := range role.Rules {
			if !slices.Contains(rule.Verbs, "get") {
				continue
			}
			require.Contains(t, expected, role.Name)
			require.Equal(t, []string{Group}, rule.APIGroups)
			require.Equal(t, []string{"get"}, rule.Verbs)
			require.Equal(t, expected[role.Name], rule.Resources)
			delete(expected, role.Name)
		}
	}
	require.Empty(t, expected)
}

func TestSharedStatusBoundaries(t *testing.T) {
	a := Authority{Writers: WriterGuard{Issuer: "i", Approver: "a", Executor: "e"}}
	r, _, _ := testRegistry(t)
	app, _, _ := applicationFixture(t)
	old := app.Request
	next := old.DeepCopy()
	req := admission.AdmissionRequest{}
	check := func(writer string) bool {
		req.UserInfo.UID = string(a.Writers[writer])
		return a.statusChange(t.Context(), r, req, old, next)
	}
	require.NoError(t, unstructured.SetNestedField(next.Object, "Reserved", "status", "issuance", "phase"))
	require.False(t, check(Approver))
	require.True(t, check(Issuer))
	old = next.DeepCopy()
	require.False(t, check(Issuer))
	require.NoError(t, unstructured.SetNestedField(next.Object, "Bound", "status", "issuance", "phase"))
	require.NoError(t, unstructured.SetNestedField(next.Object, "invented", "status", "issuance", "policyUID"))
	require.False(t, check(Issuer))
	next = old.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(next.Object, "Revoked", "status", "issuance", "phase"))
	require.True(t, check(Issuer))
	require.NoError(t, unstructured.SetNestedField(next.Object, "tampered", "status", "decision", "receiptRef"))
	require.False(t, check(Issuer))
	old = desktopRelease(t).Policy
	next = old.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(next.Object, "forged", "status", "publication", "uid"))
	require.False(t, check(Executor))
	require.False(t, check(Approver))
}
