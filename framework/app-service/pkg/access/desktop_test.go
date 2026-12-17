package access

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
)

// Two release inputs, independent of the number of registered desktops.
const desktopInputs = `
apiVersion: access.olares.io/v1alpha2
kind: AppCapabilitySet
metadata:
  name: app-service-api-v1
  namespace: os-app-access
spec:
  target:
    namespace: os-framework
    service: app-service
    portName: api
    serviceAccount: app-service-runtime
  capabilities:
    - name: read-system-envs
      method: GET
      path: /app-service/v1/systemenvs
---
apiVersion: access.olares.io/v1alpha2
kind: AppAccessPolicy
metadata:
  name: desktop-read-system-envs
  namespace: os-app-access
spec:
  system:
    source:
      namespaceType: UserSpace
      application: olares-app
      serviceAccount: system-frontend
    targetRef: app-service-api-v1
    capabilities: [read-system-envs]
  desiredState: Active
`

func desktopObjects(t *testing.T) (*unstructured.Unstructured, *unstructured.Unstructured) {
	t.Helper()
	decoder := kyaml.NewYAMLOrJSONDecoder(strings.NewReader(desktopInputs), 4096)
	set, policy := new(unstructured.Unstructured), new(unstructured.Unstructured)
	require.NoError(t, decoder.Decode(set))
	require.NoError(t, decoder.Decode(policy))
	return set, policy
}

func desktopRelease(t *testing.T) SystemRelease {
	t.Helper()
	set, policy := desktopObjects(t)
	set.SetUID("published-set")
	policy.SetUID("published-policy")
	return SystemRelease{Set: set, Policy: policy}
}

func desktop(owner string) Instance {
	return Instance{Namespace: "user-space-" + owner, NamespaceType: "UserSpace", Application: "olares-app", Account: "system-frontend", Owner: owner,
		NamespaceUID: types.UID("ns-" + owner), InstallationUID: types.UID("install-" + owner), WorkloadUID: types.UID("deployment-" + owner), AccountUID: types.UID("sa-" + owner)}
}

func TestDesktopMembership(t *testing.T) {
	r := desktopRelease(t)
	a, b, c := desktop("alice"), desktop("bob"), desktop("carol")
	registry := map[types.UID]Instance{a.InstallationUID: a, b.InstallationUID: b}
	observe := func(want ...Instance) {
		t.Helper()
		routes, got, err := r.SystemScope(r.Set.DeepCopy(), r.Policy.DeepCopy(), registry, []Instance{c, b, a, b})
		require.NoError(t, err)
		require.Equal(t, want, got)
		if len(want) == 0 {
			require.Empty(t, routes)
		} else {
			require.Equal(t, []HTTPMatch{{Method: "GET", Path: "/app-service/v1/systemenvs"}}, routes)
		}
	}
	observe(a, b)
	registry[c.InstallationUID] = c
	observe(a, b, c)
	delete(registry, b.InstallationUID)
	observe(a, c)
	clear(registry)
	observe()
}

func TestRejectIdentityDrift(t *testing.T) {
	r := desktopRelease(t)
	a, b := desktop("alice"), desktop("bob")
	for _, change := range []func(*Instance){
		func(i *Instance) { i.NamespaceUID = "new" },
		func(i *Instance) { i.InstallationUID = "new" },
		func(i *Instance) { i.WorkloadUID = "new" },
		func(i *Instance) { i.AccountUID = "new" },
		func(i *Instance) { i.Owner = "alice" },
		func(i *Instance) { i.Account = "other" },
	} {
		drift := b
		change(&drift)
		_, got, err := r.SystemScope(r.Set, r.Policy, map[types.UID]Instance{a.InstallationUID: a, b.InstallationUID: b}, []Instance{a, drift})
		require.NoError(t, err)
		require.Equal(t, []Instance{a}, got)
	}
}

func TestRejectScopeChanges(t *testing.T) {
	r := desktopRelease(t)
	a := desktop("alice")
	registry := map[types.UID]Instance{a.InstallationUID: a}
	for _, change := range []func(*SystemRelease){
		func(x *SystemRelease) { x.Policy.SetUID("new") },
		func(x *SystemRelease) { x.Set.SetUID("new") },
		func(x *SystemRelease) { x.Policy.SetNamespace("other") },
		func(x *SystemRelease) {
			defs, _, err := unstructured.NestedSlice(x.Set.Object, "spec", "capabilities")
			require.NoError(t, err)
			defs[0].(map[string]any)["method"] = "PUT"
			require.NoError(t, unstructured.SetNestedSlice(x.Set.Object, defs, "spec", "capabilities"))
		},
	} {
		x := desktopRelease(t)
		change(&x)
		routes, callers, err := r.SystemScope(x.Set, x.Policy, registry, []Instance{a})
		require.Error(t, err)
		require.Empty(t, routes)
		require.Empty(t, callers)
	}
	revoked := r.Policy.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(revoked.Object, "Revoked", "spec", "desiredState"))
	routes, callers, err := r.SystemScope(r.Set, revoked, registry, []Instance{a})
	require.NoError(t, err)
	require.Empty(t, routes)
	require.Empty(t, callers)
	for _, names := range [][]string{{}, {"read-system-envs", "unknown"}} {
		require.NoError(t, unstructured.SetNestedStringSlice(r.Policy.Object, names, "spec", "system", "capabilities"))
		_, _, err := r.SystemScope(r.Set, r.Policy, registry, []Instance{a})
		require.Error(t, err)
	}
}

func TestRejectMismatchedTarget(t *testing.T) {
	r := desktopRelease(t)
	require.NoError(t, unstructured.SetNestedField(r.Policy.Object, "other", "spec", "system", "targetRef"))
	_, _, err := r.SystemScope(r.Set, r.Policy, nil, nil)
	require.Error(t, err)
}
