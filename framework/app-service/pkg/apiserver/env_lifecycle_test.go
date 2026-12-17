package apiserver

import (
	"context"
	"errors"
	"github.com/stretchr/testify/assert"
	"net/http"
	"net/http/httptest"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	sys "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	"github.com/stretchr/testify/require"
	coordination "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestEnvironmentOwnershipAndRecovery(t *testing.T) {
	roles := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/apis/iam.kubesphere.io/v1alpha2/users", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"iam.kubesphere.io/v1alpha2","kind":"UserList","items":[{"metadata":{"name":"alice","annotations":{"bytetrade.io/owner-role":"admin"}}}]}`))
	}))
	defer roles.Close()
	store := testutil.NewFakeClient()
	h := &Handler{ctrlClient: store, kubeConfig: &rest.Config{Host: roles.URL}}
	c := restful.NewContainer()
	require.NoError(t, addServiceToContainer(c, h))
	call := func(user, method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/app-service/v1/"+path, strings.NewReader(body))
		r.Header.Set(constants.BflUserKey, user)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, "%s %s %s", user, method, path)
		return w.Body.String()
	}
	for _, path := range []string{"userenvs", "systemenvs"} {
		item := path + "/EXAMPLE"
		for _, bad := range []string{"{", "{}", `{"envName":"1_invalid"}`, `{"envName":"EXAMPLE","type":"int","value":"invalid"}`, `{"envName":"EXAMPLE","type":"int","value":"1","default":"invalid"}`} {
			call("alice", "POST", path, bad, 400)
		}
		call("alice", "POST", path, `{"envName":"FIXED","type":"string","value":"fixed"}`, 200)
		call("alice", "PUT", path+"/FIXED", `{"value":"changed"}`, 400)
		require.Contains(t, call("alice", "GET", path+"/FIXED", "", 200), "fixed")
		call("alice", "POST", path, `{"envName":"COUNT","type":"int","value":"9","required":true,"editable":true}`, 200)
		call("alice", "PUT", path+"/COUNT", `{"value":"invalid"}`, 400)
		call("alice", "PUT", path+"/COUNT", `{"value":""}`, 400)
		call("alice", "DELETE", path+"/COUNT", "", 400)
		call("alice", "PUT", path+"/MISSING", `{"value":"x"}`, 404)
		require.Contains(t, call("alice", "GET", path+"/COUNT", "", 200), `"9"`)
		const create = `{"envName":"EXAMPLE","type":"string","editable":true,"value":"original"}`
		if path == "systemenvs" {
			call("bob", "POST", path, create, 400)
		}
		require.Contains(t, call("alice", "POST", path, create, 200), "original")
		require.Contains(t, call("alice", "GET", item, "", 200), "original")
		if path == "userenvs" {
			call("bob", "GET", item, "", 404)
			call("bob", "PUT", item, `{"value":"foreign"}`, 404)
			call("bob", "DELETE", item, "", 200)
			require.Contains(t, call("alice", "GET", path, "", 200), "original")
		} else {
			for _, method := range []string{"GET", "PUT", "DELETE"} {
				call("bob", method, item, "{}", 400)
			}
		}
		call("alice", "PUT", item, "{", 400)
		require.Contains(t, call("alice", "PUT", item, `{"value":"changed"}`, 200), "changed")
		require.Contains(t, call("alice", "GET", item, "", 200), "changed")
		for _, method := range []string{"GET", "PUT", "DELETE"} {
			call("alice", method, path+"/1_invalid", "{}", 400)
		}
		ref := &sys.AppEnv{ObjectMeta: metav1.ObjectMeta{Name: "ref", Namespace: "tenant"}, AppName: "reader", AppOwner: "alice", Envs: []sys.AppEnvVar{{ValueFrom: &sys.ValueFrom{EnvName: "EXAMPLE"}}}}
		require.NoError(t, store.Create(t.Context(), ref))
		require.Contains(t, call("alice", "GET", item, "", 200), "reader")
		call("alice", "DELETE", item, "", 400)
		require.NoError(t, store.Delete(t.Context(), ref))
		call("alice", "DELETE", item, "", 200)
		call("alice", "DELETE", item, "", 200)
		call("alice", "GET", item, "", 404)
	}
	call("alice", "PUT", "userenvs", `[{"envName":"FIXED","value":"bad"}]`, 400)
	call("alice", "PUT", "userenvs", `[{"envName":"COUNT","value":"bad"}]`, 400)
	call("alice", "PUT", "userenvs", `[{"envName":"MISSING","value":"bad"}]`, 404)
	for _, name := range []string{"FIRST", "SECOND"} {
		call("alice", "POST", "userenvs", `{"envName":"`+name+`","editable":true,"type":"string","required":true,"value":"before"}`, 200)
	}
	call("alice", "PUT", "userenvs/FIRST", `{"value":""}`, 400)
	call("alice", "DELETE", "userenvs/FIRST", "", 400)
	for _, bad := range []string{"{", "[{}]", `[{"envName":"1_invalid"}]`, `[{"envName":"FIRST","value":""}]`} {
		call("alice", "PUT", "userenvs", bad, 400)
	}
	call("alice", "PUT", "userenvs", "[]", 200)
	const batch = `[{"envName":"FIRST","value":"after"},{"envName":"SECOND","value":"after"}]`
	ns := utils.UserspaceName("alice")
	release, err := h.acquireUserEnvBatchLease(t.Context(), ns)
	require.NoError(t, err)
	call("alice", "PUT", "userenvs", batch, 409)
	require.Contains(t, call("alice", "GET", "userenvs/FIRST", "", 200), "before")
	var lock coordination.Lease
	key := client.ObjectKey{Namespace: ns, Name: "env-batch-lock"}
	require.NoError(t, store.Get(t.Context(), key, &lock))
	lock.Spec.RenewTime = &metav1.MicroTime{Time: time.Now().Add(-time.Minute)}
	require.NoError(t, store.Update(t.Context(), &lock))
	releaseNext, err := h.acquireUserEnvBatchLease(t.Context(), ns)
	require.NoError(t, err)
	release()
	require.NoError(t, store.Get(t.Context(), key, &lock))
	releaseNext()
	require.True(t, apierrors.IsNotFound(store.Get(t.Context(), key, &lock)))
	require.Equal(t, 2, strings.Count(call("alice", "PUT", "userenvs", batch, 200), "after"))
	require.True(t, apierrors.IsNotFound(store.Get(t.Context(), key, &lock)))

	// A failed reference lookup must never be treated as zero referrers.
	h.ctrlClient = fake.NewClientBuilder().WithScheme(testutil.NewScheme()).WithObjects(
		&sys.UserEnv{ObjectMeta: metav1.ObjectMeta{Name: "item", Namespace: ns}, EnvVarSpec: sys.EnvVarSpec{EnvName: "ITEM"}},
		&sys.SystemEnv{ObjectMeta: metav1.ObjectMeta{Name: "item"}, EnvVarSpec: sys.EnvVarSpec{EnvName: "ITEM"}},
	).WithInterceptorFuncs(interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("unavailable")
		},
	}).Build()
	for _, path := range []string{"systemenvs/ITEM", "userenvs/ITEM"} {
		call("alice", "GET", path, "", 500)
		call("alice", "DELETE", path, "", 500)
	}
	call("alice", "GET", "userenvs", "", 500)
	require.NoError(t, h.ctrlClient.Get(t.Context(), client.ObjectKey{Namespace: ns, Name: "item"}, new(sys.UserEnv)))
	require.NoError(t, h.ctrlClient.Get(t.Context(), client.ObjectKey{Name: "item"}, new(sys.SystemEnv)))
}
