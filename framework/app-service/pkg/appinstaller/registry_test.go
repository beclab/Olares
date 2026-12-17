package appinstaller

import (
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"testing"
	"time"
)

func TestProviderRequestsRequireNamedSourceAndReceiver(t *testing.T) {
	h := &HelmOps{ctx: t.Context(), app: &appcfg.ApplicationConfig{OwnerName: "alice", AppName: "notes"}}
	require.NoError(t, h.RegisterProviderAccess())
	h.app.Permission = []appcfg.AppPermission{[]appcfg.ProviderPermission{{AppName: "files", ProviderName: "read"}}}
	require.ErrorContains(t, h.RegisterProviderAccess(), "dedicated account")
	_, err := findCapability([]unstructured.Unstructured{{}}, "os-framework", "files", "read")
	require.ErrorContains(t, err, "no published capability")
}

func TestProviderRetryDoesNotOverrideDecisions(t *testing.T) {
	now := time.Now().UTC()
	want := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"targetRef": "notes", "expiresAt": now.Add(time.Hour).Format(time.RFC3339)}}}
	want.SetAnnotations(map[string]string{"workload": "original"})
	want.SetName("request")
	want.SetNamespace("os-app-access")
	existing := want.DeepCopy()
	existing.SetUID("registered")
	require.NoError(t, checkExistingRequest(existing, want, now))
	require.Error(t, checkExistingRequest(existing, want, now.Add(time.Hour)))
	for _, p := range [][]string{{"status", "decision", "outcome", "Denied"}, {"status", "decision", "outcome", "Withdrawn"}, {"status", "issuance", "phase", "Revoked"}, {"spec", "targetRef", "another"}, {"metadata", "annotations", "workload", "replacement"}} {
		live := existing.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(live.Object, p[len(p)-1], p[:len(p)-1]...))
		require.Error(t, checkExistingRequest(live, want, now))
	}
}
