package apiserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMarketTenantAndCancellation(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, core.AddToScheme(scheme))
	require.NoError(t, iam.AddToScheme(scheme))
	control := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: access.Namespace, UID: "control", Annotations: map[string]string{access.NamespacesKey: `{"user-space-alice":"space/false"}`}}}
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-alice", UID: "space", Labels: map[string]string{security.NamespaceOwnerLabel: "alice", security.NamespaceTypeLabel: security.UserSpace, security.TenantUID: "owner"}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	owner := &iam.User{ObjectMeta: meta.ObjectMeta{Name: "alice", UID: "owner"}}
	handler := func() http.Handler {
		h := &Handler{identityReader: fake.NewClientBuilder().WithScheme(scheme).WithObjects(control, ns, owner).Build()}
		return h.marketRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), "control")
	}
	check := func(want int, r *http.Request) {
		t.Helper()
		w := httptest.NewRecorder()
		handler().ServeHTTP(w, r)
		require.Equal(t, want, w.Code)
	}
	req := func(method, path string) *http.Request {
		r := httptest.NewRequest(method, "/app-service/v1/"+path, nil)
		r.RemoteAddr = "127.0.0.1:4143"
		r.Header.Set("L5d-Client-Id", marketPeer)
		return r
	}
	check(204, req("GET", "all/apps"))
	cancel := req("POST", "apps/demo/cancel?type=operate&shared=true")
	check(403, cancel)
	cancel.Header.Set("X-Bfl-User", "alice")
	check(204, cancel)
	for _, path := range []string{"apps/demo/cancel", "apps/demo/cancel?type=other", "apps/demo/cancel?type=operate&type=other", "apps/demo/../cancel?type=operate", "apps/provider-registry/status"} {
		r := req("POST", path)
		r.Header.Set("X-Bfl-User", "alice")
		check(403, r)
	}
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.RemoteAddr = "10.0.0.1:1234" },
		func(r *http.Request) { r.Header.Add("X-Bfl-User", "bob") },
		func(r *http.Request) { r.Header.Set("Remote-User", "bob") },
		func(r *http.Request) { r.Header.Set("X-Bfl-User", "bob") },
		func(r *http.Request) { r.Header.Add("L5d-Client-Id", marketPeer) },
		func(r *http.Request) {
			r.Header.Set("L5d-Client-Id", "market-sa.other.serviceaccount.identity.os-mesh.cluster.local")
		},
	} {
		r := cancel.Clone(t.Context())
		mutate(r)
		check(403, r)
	}
	owner.UID = "new"
	check(403, cancel)
	owner.UID = "owner"
	ns.UID = "new"
	check(403, cancel)
}
