package network

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	kt "k8s.io/client-go/testing"
)

func TestControllerRefusesAnUnprotectedAPI(t *testing.T) {
	id := Identity{Installation: "install", Account: "executor", Revision: "1", HelmInstaller: "system:admin", JWKS: 8444}
	for _, missing := range []string{"installation", "account", "installer", "revision"} {
		partial := id
		switch missing {
		case "installation":
			partial.Installation = ""
		case "account":
			partial.Account = ""
		case "installer":
			partial.HelmInstaller = ""
		case "revision":
			partial.Revision = ""
		}
		require.ErrorContains(t, Run(t.Context(), nil, partial, "127.0.0.1:0"), "invalid executor configuration", missing)
	}
	invalidTrust := &rest.Config{Host: "https://127.0.0.1:1", TLSClientConfig: rest.TLSClientConfig{CAData: []byte("invalid trust root")}}
	require.ErrorContains(t, Run(t.Context(), invalidTrust, id, "127.0.0.1:0"), "root certificates")
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unrelated rejection", http.StatusForbidden)
	}))
	defer unauthorized.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.ErrorContains(t, Run(ctx, &rest.Config{Host: unauthorized.URL}, id, "127.0.0.1:0"), "write guard not active")
	probe := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case probe <- r.Method + " " + r.URL.Path + " " + r.URL.Query().Get("dryRun"):
		default:
			t.Error("unexpected call after a successful invalid write")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()
	err := Run(ctx, &rest.Config{Host: server.URL}, id, "127.0.0.1:0")
	require.ErrorContains(t, err, "write guard accepted an invalid policy")
	require.Len(t, probe, 1)
	require.Equal(t, "POST /apis/networking.k8s.io/v1/namespaces/"+ControlNamespace+"/networkpolicies All", <-probe)
}

func TestTenantHandoffDoesNotWriteUnchangedPolicies(t *testing.T) {
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "reader-alice", UID: "scope", Labels: map[string]string{"name": "reader-alice"}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	m := app.ApplicationManager{}
	m.UID = "manager"
	m.Spec.AppOwner, m.Spec.AppName, m.Spec.AppNamespace = "alice", "reader", ns.Name
	x := BuildIndex(nil, []app.ApplicationManager{m}, nil, nil)
	require.True(t, x.awaitingLabels(ns))
	require.False(t, x.verified(ns))
	require.False(t, x.HelmNamespace(ns))
	require.Empty(t, x.gatewayCallers([]core.Namespace{*ns}))
	ns.Labels[constants.ApplicationNameLabel] = "reader"
	ns.Labels[constants.ApplicationInstallUserLabel] = "alice"
	ns.Labels[security.NamespaceOwnerLabel] = "alice"
	require.True(t, x.HelmNamespace(ns))
	require.True(t, x.verified(ns))
	wrong := ns.DeepCopy()
	wrong.Labels[security.NamespaceOwnerLabel] = "bob"
	require.False(t, x.HelmNamespace(wrong))
	require.False(t, x.verified(wrong))
	require.Equal(t, map[string][]string{"alice": {ns.Name}}, x.gatewayCallers([]core.Namespace{*wrong, *ns}))

	control := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ControlNamespace, UID: "install"}}
	cat, err := Load()
	require.NoError(t, err)
	plan, err := cat.Plan(Inputs{Namespace: ns, Isolate: true}, control.UID)
	require.NoError(t, err)
	deny := plan.policies["others-np"].DeepCopy()
	deny.UID, deny.ResourceVersion = "deny", "17"
	list := &net.NetworkPolicyList{ListMeta: meta.ListMeta{ResourceVersion: "18"}, Items: []net.NetworkPolicy{*deny}}
	k := fake.NewClientset(ns, control, deny)
	stable, err := plan.apply(t.Context(), k, list.DeepCopy())
	require.NoError(t, err)
	require.True(t, stable)
	require.Empty(t, k.Actions(), "a complete, unchanged snapshot should make no API calls")
	page := list.DeepCopy()
	page.Continue = "next"
	_, err = plan.apply(t.Context(), k, page)
	require.ErrorContains(t, err, "incomplete policy inventory")
	require.Empty(t, k.Actions())

	// Simulate authoritative List versions, which the fake tracker omits.
	k.PrependReactor("list", "networkpolicies", func(kt.Action) (bool, runtime.Object, error) { return true, list.DeepCopy(), nil })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.NoError(t, WaitForApplication(ctx, k, ns))
	other := ns.DeepCopy()
	other.UID = "replacement"
	require.ErrorContains(t, WaitForApplication(ctx, k, other), "application namespace changed")

	// A second policy alongside the deny must have a live receipt.
	grant := deny.DeepCopy()
	grant.UID, grant.Name, grant.ResourceVersion = "grant", "reader-np", "19"
	list.Items = append(list.Items, *grant)
	require.ErrorContains(t, WaitForApplication(ctx, k, ns), "not found")
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: Receipt, Namespace: ControlNamespace, Annotations: map[string]string{"revision": "2"}},
		Data: map[string]string{"revision": "2", "installation": "install", "ns." + ns.Name: string(ns.UID), "policies." + ns.Name: policyRefs(ns.Name, list.Items)}}
	_, err = k.CoreV1().ConfigMaps(ControlNamespace).Create(ctx, cm, meta.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, WaitForApplication(ctx, k, ns))
	list.Items[1].ResourceVersion = "20"
	stale, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	require.ErrorIs(t, WaitForApplication(stale, k, ns), context.DeadlineExceeded)
}
