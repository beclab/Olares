package access

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func restrictRead(t *testing.T, set *unstructured.Unstructured, sources any) {
	t.Helper()
	defs, _, err := unstructured.NestedSlice(set.Object, "spec", "capabilities")
	require.NoError(t, err)
	defs[0].(map[string]any)["allowedSources"] = sources
	require.NoError(t, unstructured.SetNestedSlice(set.Object, defs, "spec", "capabilities"))
}

func TestAllowedSources(t *testing.T) {
	all := map[string]any{"type": "AnySystemApp"}
	desktopOnly := map[string]any{"type": "SystemApp", "application": "olares-app", "serviceAccount": "system-frontend"}
	reader := map[string]any{"type": "AppInstance", "namespace": "third", "application": "reader", "serviceAccount": "reader-sa"}
	for _, tc := range []struct {
		name            string
		rules           []any
		system, request bool
	}{
		{"omitted", nil, true, true},
		{"system", []any{all}, true, false},
		{"desktop", []any{desktopOnly}, true, false},
		{"different desktop account", []any{map[string]any{"type": "SystemApp", "application": "olares-app", "serviceAccount": "other"}}, false, false},
		{"reader", []any{reader}, false, true},
		{"other tenant", []any{map[string]any{"type": "AppInstance", "namespace": "other", "application": "reader", "serviceAccount": "reader-sa"}}, false, false},
		{"union", []any{reader, desktopOnly}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := desktopRelease(t)
			app, _, _ := applicationFixture(t)
			app.Set = release.Set
			if tc.rules != nil {
				restrictRead(t, app.Set, tc.rules)
			}
			caller := desktop("alice")
			live := []Instance{caller}
			registry := map[types.UID]Instance{caller.InstallationUID: caller}
			routes, callers, err := release.SystemScope(release.Set, release.Policy, registry, live)
			require.Equal(t, tc.system, err == nil)
			require.Equal(t, tc.system, len(callers) == 1 && len(routes) == 1)
			_, err = app.Scope()
			require.Equal(t, tc.request, err == nil)
		})
	}
}

func TestRequestCannotClaimSystemEligibility(t *testing.T) {
	app, receipt, now := applicationFixture(t)
	restrictRead(t, app.Set, []any{map[string]any{"type": "AnySystemApp"}})
	// Even a name and account matching a system identity cannot turn a
	// request into a reviewed platform grant.
	app.Source = desktop("alice")
	require.NoError(t, unstructured.SetNestedStringMap(app.Request.Object, map[string]string{
		"namespace": app.Source.Namespace, "application": app.Source.Application, "serviceAccount": app.Source.Account,
	}, "spec", "source"))
	_, err := app.Scope()
	require.ErrorContains(t, err, "not eligible")
	_, err = app.Issue(receipt, receipt.ApproverUID, now, nil)
	require.Error(t, err)
}

func TestAllowedSourcesBindApproval(t *testing.T) {
	app, receipt, now := applicationFixture(t)
	reader := map[string]any{"type": "AppInstance", "namespace": "third", "application": "reader", "serviceAccount": "reader-sa"}
	restrictRead(t, app.Set, []any{reader})
	require.False(t, app.Approved(receipt, receipt.ApproverUID, now))
	var err error
	receipt.Scope, err = app.Scope()
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(app.Request.Object, fmt.Sprintf("%x", receipt.Scope), "status", "decision", "scopeDigest"))
	policy, err := app.Issue(receipt, receipt.ApproverUID, now, nil)
	require.NoError(t, err)
	policy.SetUID("bound")
	record := Issuance{Receipt: receipt, PolicyUID: policy.GetUID()}
	routes, err := app.InstanceScope(policy, record, receipt.ApproverUID, now)
	require.NoError(t, err)
	require.Len(t, routes, 1)
	app.Source.InstallationUID = "replacement"
	_, err = app.InstanceScope(policy, record, receipt.ApproverUID, now)
	require.Error(t, err)
}

func TestRejectMalformedSources(t *testing.T) {
	all := map[string]any{"type": "AnySystemApp"}
	for _, bad := range []any{
		nil, "AnySystemApp", []any{}, []any{nil}, []any{all, all}, []any{map[string]any{"type": "unknown"}},
		[]any{map[string]any{"type": "AnySystemApp", "namespace": "third"}},
		[]any{map[string]any{"type": "SystemApp", "application": "*", "serviceAccount": "reader"}},
		[]any{map[string]any{"type": "AppInstance", "application": "reader", "serviceAccount": "default", "namespace": "third"}},
		[]any{map[string]any{"type": "AppInstance", "application": "reader", "serviceAccount": "reader", "namespace": "*"}},
	} {
		set := desktopRelease(t).Set
		restrictRead(t, set, bad)
		_, err := capabilityIndex(set)
		require.Error(t, err, "%v", bad)
	}
}

func TestConflictingSourceRestrictions(t *testing.T) {
	set := desktopRelease(t).Set
	receiver, _ := receiverFixture()
	restrictRead(t, set, []any{map[string]any{"type": "AnySystemApp"}})
	for _, tc := range []struct {
		method, kind, path string
		conflict           bool
	}{
		{"GET", "Exact", "/app-service/v1/systemenvs", true},
		{"GET", "PathPrefix", "/app-service/v1", true},
		{"GET", "PathPrefix", "/app-service/v", false},
		{"GET", "RegularExpression", "^/app-service/v1/.*$", true},
		{"POST", "Exact", "/app-service/v1/systemenvs", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			alias := set.DeepCopy()
			alias.SetName("alias")
			capability := map[string]any{"name": "alias", "method": tc.method, "pathType": tc.kind, "path": tc.path}
			require.NoError(t, unstructured.SetNestedSlice(alias.Object, []any{capability}, "spec", "capabilities"))
			c := Catalog{Sets: map[string]*unstructured.Unstructured{set.GetName(): set, alias.GetName(): alias}}
			require.Equal(t, tc.conflict, c.CheckSources(set, receiver) != nil)
			require.Equal(t, tc.conflict, c.CheckSources(alias, receiver) != nil)
			combined := set.DeepCopy()
			caps, _, err := unstructured.NestedSlice(combined.Object, "spec", "capabilities")
			require.NoError(t, err)
			require.NoError(t, unstructured.SetNestedSlice(combined.Object, append(caps, capability), "spec", "capabilities"))
			require.Equal(t, tc.conflict, (Catalog{}).CheckSources(combined, receiver) != nil)
		})
	}
}
