package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestBatchUpdateSystemEnvsPreservesAdministratorBoundary(t *testing.T) {
	roles := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/apis/iam.kubesphere.io/v1alpha2/users" {
			t.Errorf("unexpected role lookup: %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"iam.kubesphere.io/v1alpha2","kind":"UserList","items":[
			{"metadata":{"name":"alice","annotations":{"bytetrade.io/owner-role":"owner"}}},
			{"metadata":{"name":"bob","annotations":{"bytetrade.io/owner-role":"normal"}}},
			{"metadata":{"name":"carol","annotations":{"bytetrade.io/owner-role":"admin"}}}
		]}`))
	}))
	defer roles.Close()

	const update = `[{"envName":"TEST_SETTING","value":"updated"}]`
	for _, tc := range []struct {
		name, caller, body, envType, value string
		editable, required                 bool
		status                             int
	}{
		{"owner saves", "alice", update, "string", "updated", true, false, http.StatusOK},
		{"admin saves", "carol", update, "string", "updated", true, false, http.StatusOK},
		{"ordinary tenant denied", "bob", update, "string", "previous", true, false, http.StatusBadRequest},
		{"missing identity denied", "", update, "string", "previous", true, false, http.StatusUnauthorized},
		{"ambiguous identity denied", "bob,alice", update, "string", "previous", true, false, http.StatusUnauthorized},
		{"invalid value redacted", "alice", update, "int", "previous", true, false, http.StatusBadRequest},
		{"malformed payload", "alice", `{"value":"updated"}`, "string", "previous", true, false, http.StatusBadRequest},
		{"no changes", "alice", `[]`, "string", "previous", true, false, http.StatusOK},
		{"read-only variable", "alice", update, "string", "previous", false, false, http.StatusBadRequest},
		{"required variable", "alice", `[{"envName":"TEST_SETTING","value":""}]`, "string", "previous", true, true, http.StatusBadRequest},
		{"missing variable", "alice", `[{"envName":"OTHER","value":"updated"}]`, "string", "previous", true, false, http.StatusNotFound},
		{"missing name", "alice", `[{"value":"updated"}]`, "string", "previous", true, false, http.StatusBadRequest},
		{"invalid name", "alice", `[{"envName":"invalid/name","value":"updated"}]`, "string", "previous", true, false, http.StatusBadRequest},
	} {
		for _, path := range []string{"/systemenvs", "/settings/systemenvs"} {
			t.Run(tc.name+path, func(t *testing.T) {
				env := &sysv1alpha1.SystemEnv{
					ObjectMeta: metav1.ObjectMeta{Name: "test-setting"},
					EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "TEST_SETTING", Value: "previous", Editable: tc.editable, Required: tc.required, Type: tc.envType},
				}
				ctrlClient := testutil.NewFakeClient(env)
				handler := &Handler{ctrlClient: ctrlClient, kubeConfig: &rest.Config{Host: roles.URL}}
				rec := invokeSystemEnvSave(t, handler, path, tc.caller, tc.body)
				if rec.Code != tc.status {
					t.Fatalf("save returned HTTP %d, want %d", rec.Code, tc.status)
				}
				if tc.status != http.StatusOK && strings.Contains(rec.Body.String(), "updated") {
					t.Fatal("response exposed the rejected value")
				}
				if tc.status == http.StatusOK {
					data := rec.Body.Bytes()
					if path == "/settings/systemenvs" {
						var response struct {
							Code    *int            `json:"code"`
							Message json.RawMessage `json:"message"`
							Data    json.RawMessage `json:"data"`
						}
						if err := json.Unmarshal(data, &response); err != nil {
							t.Fatal(err)
						}
						if response.Code == nil || *response.Code != 0 || string(response.Message) != "null" || rec.Header().Get("Cache-Control") != "no-store" {
							t.Fatal("unexpected Settings response envelope or cache policy")
						}
						data = response.Data
					}
					var updates []sysv1alpha1.EnvVarSpec
					if err := json.Unmarshal(data, &updates); err != nil {
						t.Fatal(err)
					}
					if tc.body == "[]" {
						if updates == nil || len(updates) != 0 {
							t.Fatal("empty save must return an empty array")
						}
					} else if len(updates) != 1 || updates[0].EnvName != env.EnvName || updates[0].Value != tc.value {
						t.Fatal("response did not return the saved variable")
					}
				}

				var saved sysv1alpha1.SystemEnv
				if err := ctrlClient.Get(t.Context(), client.ObjectKeyFromObject(env), &saved); err != nil {
					t.Fatal(err)
				}
				if saved.Value != tc.value {
					t.Fatal("save did not preserve the expected administrator boundary")
				}
			})
		}
	}

	t.Run("Settings upstream error is redacted", func(t *testing.T) {
		const rejectedValue = "sensitive-fixture-value"
		backend := fake.NewClientBuilder().WithScheme(testutil.NewScheme()).WithInterceptorFuncs(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return errors.New(rejectedValue)
			},
		}).Build()
		handler := &Handler{ctrlClient: backend, kubeConfig: &rest.Config{Host: roles.URL}}
		rec := invokeSystemEnvSave(t, handler, "/settings/systemenvs", "alice", update)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), rejectedValue) {
			t.Fatal("Settings did not safely handle its backend error")
		}
	})

	t.Run("Settings retries after a concurrent update", func(t *testing.T) {
		const rejectedValue = "sensitive-conflict-details"
		env := &sysv1alpha1.SystemEnv{
			ObjectMeta: metav1.ObjectMeta{Name: "test-setting"},
			EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "TEST_SETTING", Value: "previous", Editable: true, Type: "string"},
		}
		conflicted := false
		backend := fake.NewClientBuilder().WithScheme(testutil.NewScheme()).WithObjects(env).WithInterceptorFuncs(interceptor.Funcs{
			Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				if !conflicted {
					conflicted = true
					return apierrors.NewConflict(schema.GroupResource{Resource: "systemenvs"}, env.Name, errors.New(rejectedValue))
				}
				return c.Patch(ctx, obj, patch, opts...)
			},
		}).Build()
		handler := &Handler{ctrlClient: backend, kubeConfig: &rest.Config{Host: roles.URL}}
		var saved sysv1alpha1.SystemEnv
		for _, tc := range []struct {
			status int
			value  string
		}{{http.StatusConflict, "previous"}, {http.StatusOK, "updated"}} {
			rec := invokeSystemEnvSave(t, handler, "/settings/systemenvs", "alice", update)
			if rec.Code != tc.status || strings.Contains(rec.Body.String(), rejectedValue) {
				t.Fatalf("got HTTP %d, want safe HTTP %d", rec.Code, tc.status)
			}
			if err := backend.Get(t.Context(), client.ObjectKeyFromObject(env), &saved); err != nil {
				t.Fatal(err)
			}
			if saved.Value != tc.value {
				t.Fatal("a concurrent save changed the persisted value before retry")
			}
		}
	})

	t.Run("Settings denies when the role cannot be verified", func(t *testing.T) {
		const internalDetail = "admin-role-provider-failure"
		unavailableRoles := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			http.Error(w, internalDetail, http.StatusServiceUnavailable)
		}))
		defer unavailableRoles.Close()
		handler := &Handler{kubeConfig: &rest.Config{Host: unavailableRoles.URL}}
		rec := invokeSystemEnvSave(t, handler, "/settings/systemenvs", "alice", update)
		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), internalDetail) {
			t.Fatal("Settings did not fail closed with a safe role lookup error")
		}
	})
}

func invokeSystemEnvSave(t *testing.T, handler *Handler, path, caller, body string) *httptest.ResponseRecorder {
	t.Helper()
	container := restful.NewContainer()
	if err := addServiceToContainer(container, handler); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/app-service/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", restful.MIME_JSON)
	if caller != "" {
		req.Header.Set(constants.BflUserKey, caller)
	}
	rec := httptest.NewRecorder()
	container.ServeHTTP(rec, req)
	return rec
}
