package access

import (
	"testing"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestStaticWritePermissions(t *testing.T) {
	want := map[string]map[string][]string{
		Registrar: {"appaccessrequests": {"create"}},
		Executor: {"appaccessrequests/status": {"update"}, "appaccesspolicies": {"create", "update"},
			"appcapabilitysets/status": {"update"}, "appaccesspolicies/status": {"update"}},
	}
	for _, role := range WriterRoles() {
		require.Contains(t, want, role.Name)
		for _, rule := range role.Rules {
			require.Len(t, rule.Resources, 1)
			require.Equal(t, []string{Group}, rule.APIGroups)
			require.Equal(t, want[role.Name][rule.Resources[0]], rule.Verbs)
			delete(want[role.Name], rule.Resources[0])
		}
		require.Empty(t, want[role.Name])
		delete(want, role.Name)
	}
	require.Empty(t, want)
}

func TestSharedStatusBoundaries(t *testing.T) {
	a := Authority{Writers: WriterGuard{Registrar: "r", Executor: "e"}}
	r, _, _ := testRegistry(t)
	app, _, now := applicationFixture(t)
	old := app.Request
	next := old.DeepCopy()
	req := admission.AdmissionRequest{}
	check := func(writer string) bool {
		req.UserInfo.UID = string(a.Writers[writer])
		return a.statusChange(t.Context(), r, req, old, next, now)
	}
	require.NoError(t, unstructured.SetNestedField(next.Object, "Reserved", "status", "issuance", "phase"))
	require.False(t, check(Registrar))
	require.False(t, check(Executor), "missing live identities")
	old = next.DeepCopy()
	require.False(t, check(Executor))
	next = old.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(next.Object, "Revoked", "status", "issuance", "phase"))
	require.True(t, check(Executor))
	require.NoError(t, unstructured.SetNestedField(next.Object, "tampered", "status", "decision", "receiptRef"))
	require.False(t, check(Executor))
	old = desktopRelease(t).Policy
	next = old.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(next.Object, "forged", "status", "publication", "uid"))
	require.False(t, check(Executor))
	require.False(t, check(Registrar))
}
