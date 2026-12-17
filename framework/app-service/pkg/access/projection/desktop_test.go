package projection

import (
	"encoding/json"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestDesktopOwner(t *testing.T) {
	i, _ := installed(t)
	g := &i.Registrations[0]
	g.Set.SetName("app-service-api-v1")
	g.Policy.SetName("desktop-read-system-envs")
	g.Policy.SetGeneration(2)
	g.Target.Service, g.Target.Account = "app-service", "app-service-runtime"
	require.NoError(t, unstructured.SetNestedField(g.Set.Object, g.Target.Service, "spec", "target", "service"))
	require.NoError(t, unstructured.SetNestedField(g.Set.Object, g.Target.Account, "spec", "target", "serviceAccount"))
	require.NoError(t, unstructured.SetNestedField(g.Policy.Object, g.Set.GetName(), "spec", "system", "targetRef"))
	require.NoError(t, unstructured.SetNestedField(g.Policy.Object, "olares-app", "spec", "system", "source", "application"))
	var objs []client.Object
	for j := range g.Callers {
		c := &g.Callers[j].Instance
		c.Application, c.Owner = "olares-app", []string{"alice", "bob"}[j]
		objs = append(objs, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: c.Namespace, UID: c.NamespaceUID}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}},
			&core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: c.Account, Namespace: c.Namespace, UID: c.AccountUID}})
	}
	peer := func(j int) string {
		return "system-frontend." + g.Callers[j].Instance.Namespace + ".serviceaccount.identity.os-mesh.cluster.local"
	}
	build := func() client.Client {
		scope := map[string]string{g.Target.Namespace: string(g.Target.NamespaceUID) + "/true"}
		objects := append([]client.Object{}, objs...)
		ids := map[string]any{}
		seen := map[string]bool{}
		for _, c := range g.Callers {
			v := c.Instance
			if seen[v.Namespace] {
				continue
			}
			seen[v.Namespace] = true
			scope[v.Namespace] = string(v.NamespaceUID) + "/false"
			ids[v.Namespace] = callerDigest(v)
			app := &unstructured.Unstructured{}
			app.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
			app.SetName(appapi.AppResourceName(v.Application, v.Namespace))
			app.SetUID(v.InstallationUID)
			app.SetAnnotations(map[string]string{access.AccountKey: string(v.AccountUID), access.WorkloadKey: string(v.WorkloadUID)})
			app.Object["spec"] = map[string]any{"owner": v.Owner, "name": v.Application, "namespace": v.Namespace, "isSysApp": true}
			objects = append(objects, app)
		}
		raw, err := json.Marshal(scope)
		require.NoError(t, err)
		n := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, UID: "pin", Annotations: map[string]string{access.NamespacesKey: string(raw)}}}
		set, p := g.Set.DeepCopy(), g.Policy.DeepCopy()
		set.Object["status"] = object{"publication": object{"uid": string(set.GetUID()), "receiver": g.Target.Pin()}}
		p.Object["status"] = object{"publication": object{"uid": string(p.GetUID()), "targetUID": string(set.GetUID())}, "identities": ids, "validUntil": i.EvidenceUntil.UTC().Format(time.RFC3339), "phase": "Applied", "observedGeneration": int64(2), "matchedInstances": int64(len(g.Callers))}
		return fake.NewClientBuilder().WithObjects(objects...).WithObjects(n, set, p).Build()
	}
	t.Run("published operations bind both tenants and the HTTP method", func(t *testing.T) {
		saved := *g
		defer func() { *g = saved }()
		g.Set, g.Policy = saved.Set.DeepCopy(), saved.Policy.DeepCopy()
		g.Set.SetName("desktop-operations-v1")
		g.Policy.SetName("desktop-operations")
		require.NoError(t, unstructured.SetNestedField(g.Policy.Object, g.Set.GetName(), "spec", "system", "targetRef"))
		require.NoError(t, unstructured.SetNestedSlice(g.Set.Object, []any{map[string]any{"name": "read", "method": "GET", "pathType": "RegularExpression", "path": "^/app-service/v1/apps/[a-z]+/env$"}}, "spec", "capabilities"))
		reader := build()
		for j, who := range []string{"alice", "bob"} {
			check := func(method, path string) string {
				return DesktopOperationOwner(t.Context(), reader, "pin", peer(j), method, path, time.Now())
			}
			require.Equal(t, who, check("GET", "/app-service/v1/apps/notes/env"))
			require.Empty(t, check("POST", "/app-service/v1/apps/notes/env"))
			require.Empty(t, check("GET", "/app-service/v1/apps/notes/env/more"))
		}
	})
	t.Run("BFL reads use an independent policy and identity", func(t *testing.T) {
		saved := *g
		defer func() { *g = saved }()
		g.Set, g.Policy = saved.Set.DeepCopy(), saved.Policy.DeepCopy()
		g.Set.SetName("bfl-app-list-v1")
		g.Policy.SetName("bfl-list-own-apps")
		set := func(o *unstructured.Unstructured, value any, keys ...string) {
			t.Helper()
			require.NoError(t, unstructured.SetNestedField(o.Object, value, keys...))
		}
		set(g.Policy, g.Set.GetName(), "spec", "system", "targetRef")
		set(g.Policy, "bfl", "spec", "system", "source", "application")
		set(g.Policy, "bytetrade-controller", "spec", "system", "source", "serviceAccount")
		g.Callers = append([]Caller(nil), saved.Callers...)
		for j := range g.Callers {
			c := &g.Callers[j].Instance
			c.Application, c.Account = "bfl", "bytetrade-controller"
			objs = append(objs, &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: c.Account, Namespace: c.Namespace, UID: c.AccountUID}})
		}
		id := "bytetrade-controller." + g.Callers[0].Instance.Namespace + ".serviceaccount.identity.os-mesh.cluster.local"
		owner := func(peer string) string { return BFLOwner(t.Context(), build(), "pin", peer, time.Now()) }
		require.Empty(t, owner(id))
		set(g.Set, []any{map[string]any{"name": "read", "method": "GET", "path": BFLListPath}}, "spec", "capabilities")
		require.Equal(t, "alice", owner(id))
		require.Empty(t, owner(peer(0)))
		require.Empty(t, DesktopOwner(t.Context(), build(), "pin", id, time.Now()))
		g.Callers[0].Instance.Owner = "bob"
		require.Empty(t, owner(id))
	})
	c := build()
	now := time.Now()
	owner := func(id string) string { return DesktopOwner(t.Context(), c, "pin", id, now) }
	require.Equal(t, "alice", owner(peer(0)))
	require.Equal(t, "bob", owner(peer(1)))
	require.Empty(t, owner("unknown"))
	require.Empty(t, DesktopOwner(t.Context(), c, "wrong", peer(0), now))
	require.Empty(t, DesktopOwner(t.Context(), c, "pin", peer(0), i.EvidenceUntil))
	for _, edit := range []func(*unstructured.Unstructured){
		func(p *unstructured.Unstructured) { p.SetGeneration(3) },
		func(p *unstructured.Unstructured) {
			require.NoError(t, unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"))
		},
		func(p *unstructured.Unstructured) {
			require.NoError(t, unstructured.SetNestedField(p.Object, int64(1), "status", "matchedInstances"))
		},
	} {
		c = build()
		p := g.Policy.DeepCopy()
		require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(p), p))
		edit(p)
		require.NoError(t, c.Update(t.Context(), p))
		require.Empty(t, owner(peer(0)))
	}
	t.Run("broader reviewed paths cannot authorize the fixed read", func(t *testing.T) {
		saved := g.Set
		defer func() { g.Set = saved }()
		for kind, value := range map[string]string{"PathPrefix": DesktopReadPath, "RegularExpression": "^/app-service/v1/[a-z]+$"} {
			g.Set = saved.DeepCopy()
			caps, ok, err := unstructured.NestedSlice(g.Set.Object, "spec", "capabilities")
			require.NoError(t, err)
			require.True(t, ok)
			item := caps[0].(map[string]any)
			require.Equal(t, DesktopReadPath, item["path"])
			item["pathType"], item["path"] = kind, value
			require.NoError(t, unstructured.SetNestedSlice(g.Set.Object, caps, "spec", "capabilities"))
			require.Empty(t, DesktopOwner(t.Context(), build(), "pin", peer(0), now))
		}
	})
	objs[1].SetUID("recreated")
	c = build()
	require.Empty(t, owner(peer(0)))
	require.Equal(t, "bob", owner(peer(1)))
	g.Callers = append(g.Callers, g.Callers[1])
	c = build()
	require.Empty(t, owner(peer(1)))
}
