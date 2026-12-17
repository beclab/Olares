package access

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestOnePolicyPerRequest(t *testing.T) {
	a, receipt, now := applicationFixture(t)
	p, err := a.Issue(receipt, "approver", now, nil)
	require.NoError(t, err)
	require.Equal(t, "request-req", p.GetName())
	retry, err := a.Issue(receipt, "approver", now, nil)
	require.NoError(t, err)
	require.Equal(t, p, retry)
	record := Issuance{Receipt: receipt}
	_, err = a.Issue(receipt, "approver", now, &record)
	require.Error(t, err)
	p.SetUID("persisted")
	_, err = a.InstanceScope(p, record, "approver", now)
	require.Error(t, err)
	record.PolicyUID = p.GetUID()
	routes, err := a.InstanceScope(p, record, "approver", now)
	require.NoError(t, err)
	require.Equal(t, []HTTPMatch{{Method: "GET", Path: "/app-service/v1/systemenvs"}}, routes)
	_, err = a.InstanceScope(p, record, "approver", now.Add(24*time.Hour))
	require.Error(t, err)
	replacement := p.DeepCopy()
	replacement.SetUID("different")
	_, err = a.InstanceScope(replacement, record, "approver", now)
	require.Error(t, err)
	revoked := p.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(revoked.Object, "Revoked", "spec", "desiredState"))
	_, err = a.InstanceScope(revoked, record, "approver", now)
	require.Error(t, err)
	record.Revoked = true
	_, err = a.InstanceScope(p, record, "approver", now)
	require.Error(t, err)
	_, err = a.Issue(receipt, "approver", now, &record)
	require.Error(t, err)
}
