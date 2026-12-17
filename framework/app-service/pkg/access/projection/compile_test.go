package projection

import (
	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
)

func TestRevocationKeepsInfrastructure(t *testing.T) {
	spaces := map[string]types.UID{"user-space-alice": "a", "user-space-bob": "b", "os-framework": "target"}
	listeners := []Listener{apiListener()}
	result, err := Compile(spaces, listeners, nil, time.Now())
	require.NoError(t, err)
	require.Len(t, result.Network, 6)
	require.Len(t, result.Mesh, 1)
	require.Equal(t, "Server", result.Mesh[0].GetKind())
	for _, p := range result.Network {
		require.Contains(t, []string{"allow-same-namespace", "mesh-inbound"}, p.Name)
	}
	incomplete, err := Compile(spaces, listeners, []Binding{{}}, time.Now())
	require.Error(t, err)
	require.Empty(t, incomplete)
	delete(spaces, "os-framework")
	_, err = Compile(spaces, listeners, nil, time.Now())
	require.Error(t, err)
}

func TestCompileRequiresRegisteredCallers(t *testing.T) {
	decode := func(raw string) *unstructured.Unstructured {
		var obj unstructured.Unstructured
		require.NoError(t, obj.UnmarshalJSON([]byte(raw)))
		return &obj
	}
	set := decode(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppCapabilitySet","metadata":{"name":"v1","uid":"set","namespace":"os-app-access"},"spec":{"capabilities":[{"name":"read","method":"GET","path":"/read"}]}}`)
	policy := decode(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessPolicy","metadata":{"name":"test","uid":"policy","namespace":"os-app-access"},"spec":{"desiredState":"Active","system":{"source":{"namespaceType":"UserSpace","application":"desktop","serviceAccount":"desktop"},"targetRef":"v1","capabilities":["read"]}}}`)
	i := access.Instance{Namespace: "user-space-alice", NamespaceType: "UserSpace", Application: "desktop", Account: "desktop", Owner: "alice", InstallationUID: "a", NamespaceUID: "ns", AccountUID: "sa", WorkloadUID: "deploy"}
	b := Binding{Release: &access.SystemRelease{Set: set.DeepCopy(), Policy: policy.DeepCopy()}, Set: set, Policy: policy, Callers: []Caller{{Instance: i}}, Registered: map[types.UID]access.Instance{"a": i}}
	matches, callers, err := b.resolve(time.Now())
	require.NoError(t, err)
	require.Equal(t, []access.HTTPMatch{{Method: "GET", Path: "/read"}}, matches)
	require.Equal(t, b.Callers, callers)
	t.Run("ineligible system source leaves only the deny listener", func(t *testing.T) {
		denied := b
		denied.Set = b.Set.DeepCopy()
		require.NoError(t, unstructured.SetNestedSlice(denied.Set.Object, []any{map[string]any{
			"name": "read", "method": "GET", "path": "/read",
			"allowedSources": []any{map[string]any{"type": "SystemApp", "application": "other", "serviceAccount": "desktop"}},
		}}, "spec", "capabilities"))
		denied.Release = &access.SystemRelease{Set: denied.Set.DeepCopy(), Policy: b.Release.Policy}
		intent, err := Compile(map[string]types.UID{"os-framework": "target"}, []Listener{apiListener()}, []Binding{denied}, time.Now())
		require.NoError(t, err)
		require.Empty(t, intent.grants)
		require.Len(t, intent.Mesh, 1)
		require.Equal(t, "Server", intent.Mesh[0].GetKind())
		require.Equal(t, "deny", intent.Mesh[0].Object["spec"].(map[string]any)["accessPolicy"])
	})
	_, err = Compile(nil, nil, []Binding{b}, time.Now())
	require.ErrorContains(t, err, "incomplete receiver")
	b.Registered = nil
	result, err := Compile(nil, nil, []Binding{b}, time.Now())
	require.NoError(t, err)
	require.Empty(t, result)
	b.Approval = &Approval{}
	_, _, err = b.resolve(time.Now())
	require.Error(t, err)
	b.Release = nil
	_, _, err = b.resolve(time.Now())
	require.Error(t, err)
}

func TestWithdrawnInstancePreservesOnlySharedTransport(t *testing.T) {
	var req, policy unstructured.Unstructured
	require.NoError(t, req.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessRequest","metadata":{"name":"r","namespace":"os-app-access","uid":"uid-1"},"spec":{"expiresAt":"2026-12-15T00:00:00Z"},"status":{"decision":{"outcome":"Approved","receiptRef":"receipt-1"}}}`)))
	require.NoError(t, policy.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessPolicy","metadata":{"name":"request-uid-1","namespace":"os-app-access","uid":"uid-2"},"spec":{"requestRef":"r","desiredState":"Active"}}`)))
	binding := Binding{Policy: &policy, Approval: &Approval{Request: &req}}
	expiry := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	_, _, err := binding.resolve(expiry.Add(-time.Second))
	require.Error(t, err)
	result, err := Compile(map[string]types.UID{"os-framework": "target"}, []Listener{apiListener()}, []Binding{binding}, expiry)
	require.NoError(t, err)
	require.Len(t, result.Network, 2)
	require.Len(t, result.Mesh, 1)
	require.Equal(t, "Server", result.Mesh[0].GetKind())
}
