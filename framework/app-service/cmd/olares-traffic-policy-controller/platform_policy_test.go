package main

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The standalone controller runs throughout this test. envtest supplies the
// Kubernetes API; only the route status normally supplied by Linkerd is simulated.
func verifyLivePlatformHTTP(t *testing.T, ctx context.Context, c client.Client) {
	t.Helper()
	const ns = "os-platform"
	create := func(o client.Object) {
		t.Helper()
		if err := c.Create(ctx, o); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
	}
	create(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}})
	create(&rbac.Role{ObjectMeta: meta.ObjectMeta{Name: "release-writer-fixture", Namespace: ns}, Rules: []rbac.PolicyRule{
		{APIGroups: []string{"policy.linkerd.io"}, Resources: []string{"servers", "authorizationpolicies", "meshtlsauthentications"}, Verbs: []string{"get", "list", "create", "update", "delete"}},
		{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get", "list", "create", "update", "delete"}},
	}})
	create(&rbac.RoleBinding{ObjectMeta: meta.ObjectMeta{Name: "release-writer-fixture", Namespace: ns}, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: "release-writer-fixture"}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: "kube-system", Name: catalog.Owner}}})
	create(&core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: fm.PlatformRecord, Namespace: ns, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Data: map[string]string{"phase": "enabled"}})
	policy := func() *unstructured.Unstructured {
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(platform.Resource.GroupVersion().WithKind("PlatformTrafficPolicy"))
		return o
	}
	edit := func(count int) {
		t.Helper()
		require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
			o := policy()
			if err := c.Get(ctx, client.ObjectKey{Name: platform.Name}, o); err != nil {
				return err
			}
			callers, _, _ := unstructured.NestedMap(o.Object, "spec", "callers")
			callers["fixture-reader"] = map[string]any{"namespace": "os-framework", "serviceAccount": "report-reader", "selector": map[string]any{"app": "fixture-report-reader"}}
			calls, _, _ := unstructured.NestedSlice(o.Object, "spec", "protectedHTTP")
			calls = slices.DeleteFunc(calls, func(v any) bool {
				id := v.(map[string]any)["id"]
				return id == "fixture-summary" || id == "fixture-details"
			})
			for _, id := range []string{"fixture-summary", "fixture-details"}[:count] {
				calls = append(calls, map[string]any{"id": id, "callerRef": "fixture-reader", "listenerRef": "tapr-http", "method": "GET", "path": map[string]any{"type": "Exact", "value": "/" + id}})
			}
			if err := unstructured.SetNestedMap(o.Object, callers, "spec", "callers"); err != nil {
				return err
			}
			if err := unstructured.SetNestedSlice(o.Object, calls, "spec", "protectedHTTP"); err != nil {
				return err
			}
			return c.Update(ctx, o)
		}))
	}
	get := func(id, kind string) (*unstructured.Unstructured, error) {
		o := &unstructured.Unstructured{}
		gvr, _ := fm.Resource(kind)
		o.SetGroupVersionKind(schema.GroupVersionKind{Group: gvr.Group, Version: gvr.Version, Kind: kind})
		err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: id}, o)
		return o, err
	}
	eventually := func(name string, f func() (bool, error)) {
		t.Helper()
		err := wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, 45*time.Second, true, func(context.Context) (bool, error) { return f() })
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	transport := func() (bool, error) {
		var np netv1.NetworkPolicy
		err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: "transport-http-tapr-http"}, &np)
		if err != nil {
			return false, client.IgnoreNotFound(err)
		}
		for _, r := range np.Spec.Ingress {
			for _, p := range r.From {
				if p.PodSelector != nil && p.PodSelector.MatchLabels["app"] == "fixture-report-reader" {
					return true, nil
				}
			}
		}
		return false, nil
	}
	edit(2)
	for _, id := range []string{"fixture-summary", "fixture-details"} {
		eventually("mesh grant "+id, func() (bool, error) {
			_, err := get(id, "AuthorizationPolicy")
			return err == nil, client.IgnoreNotFound(err)
		})
		identity, err := get(id, "MeshTLSAuthentication")
		require.NoError(t, err)
		refs, _, _ := unstructured.NestedSlice(identity.Object, "spec", "identityRefs")
		require.Equal(t, []any{map[string]any{"kind": "ServiceAccount", "name": "report-reader", "namespace": "os-framework"}}, refs)
		r, err := get(id, "HTTPRoute")
		require.NoError(t, err)
		rs, _, _ := unstructured.NestedSlice(r.Object, "spec", "rules")
		match := rs[0].(map[string]any)["matches"].([]any)[0].(map[string]any)
		require.Equal(t, "GET", match["method"])
		require.Equal(t, map[string]any{"type": "Exact", "value": "/" + id}, match["path"])
	}
	allowed, err := transport()
	require.NoError(t, err)
	require.False(t, allowed)
	for _, id := range []string{"fixture-summary", "fixture-details"} {
		o, err := get(id, "HTTPRoute")
		require.NoError(t, err)
		o.Object["status"] = map[string]any{"parents": []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "tapr-http"}, "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": o.GetGeneration(), "reason": "Accepted", "message": "envtest controller fixture", "lastTransitionTime": time.Now().UTC().Format(time.RFC3339)}}}}}
		require.NoError(t, c.Status().Update(ctx, o))
	}
	eventually("accepted caller ingress", transport)
	eventually("CR reports the live route and NP", func() (bool, error) {
		o := policy()
		if err := c.Get(ctx, client.ObjectKey{Name: platform.Name}, o); err != nil {
			return false, err
		}
		rows, _, err := unstructured.NestedSlice(o.Object, "status", "rules")
		for _, row := range rows {
			r := row.(map[string]any)
			if r["id"] == "fixture-summary" {
				return r["meshAccepted"] == true && r["transportReady"] == true, err
			}
		}
		return false, err
	})
	// A syntactically valid CR with an unresolved caller must leave the last
	// good revision running and expose the failed generation to the operator.
	require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		o := policy()
		if err := c.Get(ctx, client.ObjectKey{Name: platform.Name}, o); err != nil {
			return err
		}
		callers, _, _ := unstructured.NestedMap(o.Object, "spec", "callers")
		delete(callers, "fixture-reader")
		if err := unstructured.SetNestedMap(o.Object, callers, "spec", "callers"); err != nil {
			return err
		}
		return c.Update(ctx, o)
	}))
	eventually("invalid generation rejected", func() (bool, error) {
		o := policy()
		if err := c.Get(ctx, client.ObjectKey{Name: platform.Name}, o); err != nil {
			return false, err
		}
		observed, _, _ := unstructured.NestedInt64(o.Object, "status", "observedGeneration")
		loaded, _, _ := unstructured.NestedInt64(o.Object, "status", "loadedGeneration")
		cs, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
		return observed == o.GetGeneration() && loaded < observed && len(cs) == 1 && cs[0].(map[string]any)["status"] == "False", nil
	})
	allowed, err = transport()
	require.NoError(t, err)
	require.True(t, allowed)
	edit(1)
	eventually("withdraw one route", func() (bool, error) {
		for _, kind := range []string{"AuthorizationPolicy", "MeshTLSAuthentication", "HTTPRoute"} {
			_, err := get("fixture-details", kind)
			if !apierrors.IsNotFound(err) {
				return false, err
			}
		}
		_, err := get("fixture-summary", "AuthorizationPolicy")
		if err != nil {
			return false, fmt.Errorf("remaining route: %w", err)
		}
		return transport()
	})
	edit(0)
	eventually("withdraw final caller and route", func() (bool, error) {
		_, err := get("fixture-summary", "AuthorizationPolicy")
		if !apierrors.IsNotFound(err) {
			return false, err
		}
		p, err := transport()
		return !p, err
	})
}
