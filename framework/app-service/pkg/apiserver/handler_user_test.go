package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/emicklei/go-restful/v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestCreateUserChecksCapacityBeforeDirectoryWrite(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{iamv1alpha2.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	actor := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{
		Name: "admin", Annotations: map[string]string{users.UserAnnotationOwnerRole: "admin"},
	}}
	store := fake.NewClientBuilder().WithScheme(scheme).WithObjects(actor).Build()
	h := &Handler{
		ctrlClient: store, identityReader: store,
		userDirectory: directoryDeleteStub{},
	}
	raw := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"alice@olares.cn","owner_role":"normal","password":"test-password"}`))
	raw.Header.Set("Content-Type", "application/json")
	raw.Header.Set(constants.BflUserKey, actor.Name)
	req := restful.NewRequest(raw)
	req.SetAttribute(constants.UserContextAttribute, actor.Name)
	recorder := httptest.NewRecorder()
	h.createUser(req, restful.NewResponse(recorder))
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "insufficient cluster pod capacity") {
		t.Fatalf("unexpected capacity response: %d %s", recorder.Code, recorder.Body.String())
	}
}

type directoryDeleteStub struct {
	get         func(string) (users.DirectoryUser, error)
	getIdentity func(string) (users.DirectoryUser, error)
	delete      func(string, string) error
}

func (directoryDeleteStub) Create(context.Context, users.DirectoryCreateRequest) (users.DirectoryUser, error) {
	panic("unexpected create in delete user test")
}

func (s directoryDeleteStub) Get(_ context.Context, username string) (users.DirectoryUser, error) {
	return s.get(username)
}

func (s directoryDeleteStub) GetIdentity(_ context.Context, username string) (users.DirectoryUser, error) {
	return s.getIdentity(username)
}

func (s directoryDeleteStub) Delete(_ context.Context, username, uuid string) error {
	return s.delete(username, uuid)
}

func TestDeleteUserUsesAutheliaUUID(t *testing.T) {
	const directoryUUID = "70fdc7c7-b099-3a9f-a0ce-916a88690cee"
	scheme := runtime.NewScheme()
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		crAnnotation string
		role         string
		lookupStatus int
		deleteStatus int
		wantStatus   int
		expectedUUID string
		deleting     bool
	}{
		{"linked UUID", directoryUUID, "normal", http.StatusOK, http.StatusNoContent, http.StatusOK, "", false},
		{"no CR UUID annotation", "", "normal", http.StatusOK, 0, http.StatusConflict, "", false},
		{"stale CR UUID annotation", "00000000-0000-0000-0000-000000000001", "normal", http.StatusOK, 0, http.StatusConflict, "", false},
		{"directory synchronization pending", "", "", http.StatusNotFound, 0, http.StatusConflict, "", false},
		{"directory user is owner", "", "owner", http.StatusOK, 0, http.StatusForbidden, "", false},
		{"admin cannot delete a directory peer", directoryUUID, "admin", http.StatusOK, 0, http.StatusForbidden, "", false},
		{"UUID conflict on deletion", directoryUUID, "normal", http.StatusOK, http.StatusConflict, http.StatusConflict, "", false},
		{"retry after deletion", directoryUUID, "", http.StatusNotFound, 0, http.StatusOK, directoryUUID, true},
		{"retry cannot delete recreated user", directoryUUID, "normal", 0, 0, http.StatusConflict, "00000000-0000-0000-0000-000000000001", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actor := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "admin", Annotations: map[string]string{users.UserAnnotationOwnerRole: "admin"}}}
			user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{users.UserAnnotationOwnerRole: "normal"}}}
			user.Status.State = "Created"
			if tc.deleting {
				now := metav1.Now()
				user.DeletionTimestamp = &now
				user.Finalizers = []string{users.UserFinalizer}
			}
			if tc.crAnnotation != "" {
				user.Annotations[users.DirectoryUUIDAnnotation] = tc.crAnnotation
			}
			store := fake.NewClientBuilder().WithScheme(scheme).WithObjects(actor, user).Build()
			lookups, deletes := 0, 0
			h := &Handler{ctrlClient: store, identityReader: store, userDirectory: directoryDeleteStub{
				get: func(username string) (users.DirectoryUser, error) {
					lookups++
					if username != "alice" {
						t.Fatalf("unexpected lookup for %q", username)
					}
					if tc.lookupStatus != http.StatusOK {
						return users.DirectoryUser{}, &users.DirectoryStatusError{Status: tc.lookupStatus}
					}
					return users.DirectoryUser{Username: username, UUID: directoryUUID, Role: tc.role}, nil
				},
				delete: func(username, uuid string) error {
					deletes++
					if lookups != 1 || username != "alice" || uuid != directoryUUID {
						t.Fatalf("delete did not use the Authelia UUID: %q %q", username, uuid)
					}
					if tc.deleteStatus == http.StatusNoContent {
						return nil
					}
					return &users.DirectoryStatusError{Status: tc.deleteStatus}
				},
			}}
			ws := new(restful.WebService).Path("/app-service/v1")
			ws.Route(ws.DELETE("/users/{user}").To(func(req *restful.Request, resp *restful.Response) {
				req.SetAttribute(constants.UserContextAttribute, actor.Name)
				req.Request.Header.Set(constants.BflUserKey, actor.Name)
				h.deleteUser(req, resp)
			}))
			c := restful.NewContainer().Add(ws)
			resp := httptest.NewRecorder()
			c.ServeHTTP(resp, httptest.NewRequest(http.MethodDelete, "/app-service/v1/users/alice?uuid="+tc.expectedUUID, nil))
			if resp.Code != tc.wantStatus || (lookups == 1) != (tc.lookupStatus != 0) || (deletes == 1) != (tc.deleteStatus != 0) {
				t.Fatalf("status %d, lookups %d, deletes %d, body %s", resp.Code, lookups, deletes, resp.Body.String())
			}
			if err := store.Get(t.Context(), client.ObjectKey{Name: user.Name}, user); err != nil {
				t.Fatal(err)
			}
			if (user.Annotations[users.AnnotationUserDeleter] == actor.Name) != (tc.deleteStatus != 0) {
				t.Fatal("unexpected deleter annotation")
			}
		})
	}
}

func TestUserStatusDistinguishesProjectionFromDeletion(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{
		users.UserAnnotationZoneKey: "alice.olares.example",
	}}}
	user.Status.State = "Created"
	actor := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "admin", Annotations: map[string]string{users.UserAnnotationOwnerRole: "admin"}}}
	identities := fake.NewClientBuilder().WithScheme(scheme).WithObjects(actor).Build()
	initializing := user.DeepCopy()
	initializing.Status.State = ""
	for _, tc := range []struct {
		name          string
		cached, live  *iamv1alpha2.User
		liveErr       error
		directoryCode int
		wantHTTP      int
		wantStatus    string
	}{
		{name: "cache hit", cached: user, wantHTTP: http.StatusOK, wantStatus: "Created"},
		{name: "cache is stale", live: user, wantHTTP: http.StatusOK, wantStatus: "Created"},
		{name: "CR has no state yet", live: initializing, wantHTTP: http.StatusOK, wantStatus: "Creating"},
		{name: "directory committed before projection", directoryCode: http.StatusOK, wantHTTP: http.StatusOK, wantStatus: "Creating"},
		{name: "user deleted", directoryCode: http.StatusNotFound, wantHTTP: http.StatusOK, wantStatus: "Deleted"},
		{name: "directory unavailable", directoryCode: http.StatusServiceUnavailable, wantHTTP: http.StatusServiceUnavailable},
		{name: "Kubernetes unavailable", liveErr: apierrors.NewServiceUnavailable("API unavailable"), wantHTTP: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := fake.NewClientBuilder().WithScheme(scheme)
			if tc.cached != nil {
				cache.WithObjects(tc.cached.DeepCopy())
			}
			liveReads := 0
			live := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					liveReads++
					if tc.liveErr != nil {
						return tc.liveErr
					}
					return c.Get(ctx, key, obj, opts...)
				},
			})
			if tc.live != nil {
				live.WithObjects(tc.live.DeepCopy())
			}
			lookups := 0
			h := &Handler{ctrlClient: cache.Build(), apiReader: live.Build(), identityReader: identities, userDirectory: directoryDeleteStub{
				getIdentity: func(username string) (users.DirectoryUser, error) {
					lookups++
					if username != "alice" || tc.directoryCode == 0 {
						t.Fatalf("unexpected directory lookup: %q", username)
					}
					if tc.directoryCode != http.StatusOK {
						return users.DirectoryUser{}, &users.DirectoryStatusError{Status: tc.directoryCode}
					}
					return users.DirectoryUser{Username: username, UUID: "70fdc7c7-b099-3a9f-a0ce-916a88690cee"}, nil
				},
			}}
			ws := new(restful.WebService).Path("/app-service/v1")
			ws.Route(ws.GET("/users/{user}/status").To(func(req *restful.Request, resp *restful.Response) {
				req.SetAttribute(constants.UserContextAttribute, actor.Name)
				req.Request.Header.Set(constants.BflUserKey, actor.Name)
				h.userStatus(req, resp)
			}))
			resp := httptest.NewRecorder()
			restful.NewContainer().Add(ws).ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/app-service/v1/users/alice/status", nil))
			var result struct {
				Data struct{ Status string }
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
				t.Fatalf("invalid response: %v", err)
			}
			if resp.Code != tc.wantHTTP || result.Data.Status != tc.wantStatus || (liveReads == 1) != (tc.cached == nil) || (lookups == 1) != (tc.directoryCode != 0) {
				t.Fatalf("HTTP %d, live reads %d, directory lookups %d, body %s", resp.Code, liveReads, lookups, resp.Body.String())
			}
		})
	}
}

func TestUserDetailsIncludeDirectoryUUID(t *testing.T) {
	const directoryUUID = "70fdc7c7-b099-3a9f-a0ce-916a88690cee"
	scheme := runtime.NewScheme()
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{
		Name: "alice", UID: "kubernetes-user-uid",
		Annotations: map[string]string{users.DirectoryUUIDAnnotation: directoryUUID},
	}}
	store := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user).Build()
	h := &Handler{ctrlClient: store, identityReader: store}
	ws := new(restful.WebService).Path("/users")
	ws.Route(ws.GET("/{user}").To(func(req *restful.Request, resp *restful.Response) {
		req.SetAttribute(constants.UserContextAttribute, user.Name)
		req.Request.Header.Set(constants.BflUserKey, user.Name)
		h.handleUser(req, resp)
	}))
	container := restful.NewContainer().Add(ws)

	detail := httptest.NewRecorder()
	container.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/users/alice", nil))
	var response struct{ Data UserInfo }
	if err := json.Unmarshal(detail.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.UID != string(user.UID) || response.Data.UUID != directoryUUID {
		t.Fatalf("expected distinct Kubernetes UID and directory UUID, got %+v", response.Data)
	}
}
