package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	sys "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/emicklei/go-restful/v3"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestSystemEnvRoleRefresh(t *testing.T) {
	scheme := testutil.NewScheme()
	require.NoError(t, iam.AddToScheme(scheme))
	actor := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{users.UserAnnotationOwnerRole: "admin"}}}
	env := &sys.SystemEnv{ObjectMeta: metav1.ObjectMeta{Name: "example"}, EnvVarSpec: sys.EnvVarSpec{EnvName: "EXAMPLE"}}
	ref := sys.AppEnvVar{ValueFrom: &sys.ValueFrom{EnvName: "EXAMPLE"}}
	app := &sys.AppEnv{ObjectMeta: metav1.ObjectMeta{Name: "notes", Namespace: "private"}, AppName: "notes", AppOwner: "bob", Envs: []sys.AppEnvVar{ref, ref}}
	identities := fake.NewClientBuilder().WithScheme(scheme).WithObjects(actor).Build()
	reads := 0
	backend := fake.NewClientBuilder().WithScheme(scheme).WithObjects(env, app).WithInterceptorFuncs(interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			reads++
			return c.List(ctx, list, opts...)
		},
	}).Build()
	h := &Handler{kubeConfig: &rest.Config{Host: "https://localhost.invalid"}, ctrlClient: backend, identityReader: identities}
	container := restful.NewContainer()
	require.NoError(t, addServiceToContainer(container, h))
	read := func(user string, status int) []SystemEnvDetail {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/app-service/v1/systemenvs", nil)
		req.Header.Set(constants.BflUserKey, user)
		w := httptest.NewRecorder()
		container.ServeHTTP(w, req)
		require.Equal(t, status, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if status != http.StatusOK {
			return nil
		}
		var result []SystemEnvDetail
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Len(t, result, 1)
		require.Equal(t, "EXAMPLE", result[0].EnvName)
		return result
	}
	read("unknown", http.StatusUnauthorized)
	require.Zero(t, reads)
	require.Equal(t, []AppEnvReferrer{{AppName: "notes", AppOwner: "bob", Namespace: "private"}}, read("alice", http.StatusOK)[0].ReferencedBy)
	require.Equal(t, 2, reads)
	for _, role := range []string{"normal", "unknown"} {
		require.NoError(t, identities.Get(t.Context(), client.ObjectKey{Name: "alice"}, actor))
		actor.Annotations[users.UserAnnotationOwnerRole] = role
		require.NoError(t, identities.Update(t.Context(), actor))
		if role == "normal" {
			require.Empty(t, read("alice", http.StatusOK)[0].ReferencedBy)
		} else {
			read("alice", http.StatusForbidden)
		}
		require.Equal(t, 3, reads)
	}
}
