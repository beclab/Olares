package controllers

import (
	"context"
	"errors"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/users"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

type createDirectoryUserFunc func(context.Context, users.DirectoryCreateRequest) (users.DirectoryUser, error)

func (f createDirectoryUserFunc) Create(ctx context.Context, request users.DirectoryCreateRequest) (users.DirectoryUser, error) {
	return f(ctx, request)
}

func (createDirectoryUserFunc) Delete(context.Context, string, string) error {
	panic("unexpected directory deletion during synchronization")
}

func TestSyncDirectoryUserClearsPasswordOnlyAfterAutheliaSuccess(t *testing.T) {
	const userUUID = "cbca5394-5ae9-36f8-8d2d-86ba10327fe4"
	scheme := runtime.NewScheme()
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := sysv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"success", "missing Olares Name annotation", "request failed", "password changed during request", "Olares Name changed during request"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			user := &iamv1alpha2.User{
				ObjectMeta: metav1.ObjectMeta{Name: "first", UID: "crd-uid", Annotations: map[string]string{
					users.UserAnnotationSyncToLldapKey: "true", users.UserAnnotationOwnerRole: "owner", users.AnnotationUserCreator: "cli",
					users.UserAnnotationTerminusNameKey: "first@custom.example",
				}},
				Spec: iamv1alpha2.UserSpec{InitialPassword: "fixture-password", Email: "first@example.com", DisplayName: "First"},
			}
			terminus := &sysv1alpha1.Terminus{ObjectMeta: metav1.ObjectMeta{Name: "terminus"}}
			terminus.Spec.Settings = map[string]string{"domainName": "olares.cn"}
			wantOlaresName := "first@custom.example"
			if scenario == "missing Olares Name annotation" {
				delete(user.Annotations, users.UserAnnotationTerminusNameKey)
				wantOlaresName = "first@olares.cn"
			}
			store := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user, terminus).Build()
			key := client.ObjectKey{Name: user.Name}
			controller := &UserController{Client: store, directory: createDirectoryUserFunc(func(ctx context.Context, request users.DirectoryCreateRequest) (users.DirectoryUser, error) {
				if request.Source != users.DirectorySourceCRDSync || request.CRDUID != string(user.UID) || request.Role != "owner" || request.Password != user.Spec.InitialPassword {
					t.Fatal("unexpected bootstrap sync request")
				}
				if request.OlaresName != wantOlaresName {
					t.Fatalf("bootstrap Olares Name = %q, want %q", request.OlaresName, wantOlaresName)
				}
				switch scenario {
				case "request failed":
					return users.DirectoryUser{}, errors.New("directory unavailable")
				case "password changed during request", "Olares Name changed during request":
					var current iamv1alpha2.User
					if err := store.Get(ctx, key, &current); err != nil {
						t.Fatal(err)
					}
					if scenario == "password changed during request" {
						current.Spec.InitialPassword = "new-fixture-password"
					} else {
						current.Annotations[users.UserAnnotationTerminusNameKey] = "first@renamed.example"
					}
					if err := store.Update(ctx, &current); err != nil {
						t.Fatal(err)
					}
				}
				return users.DirectoryUser{Username: "first", Role: "owner", UUID: userUUID}, nil
			})}
			if err := controller.syncDirectoryUser(ctx, user); (err == nil) != (scenario == "success" || scenario == "missing Olares Name annotation") {
				t.Fatalf("unexpected result: %v", err)
			}
			var current iamv1alpha2.User
			if err := store.Get(ctx, key, &current); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "success", "missing Olares Name annotation":
				if current.Spec.InitialPassword != "" || current.Annotations[users.DirectoryUUIDAnnotation] != userUUID || current.Annotations[users.UserAnnotationSyncedToLldapKeyy] != "true" {
					t.Fatal("sync success must save the directory UUID and clear the initial password")
				}
			case "request failed", "Olares Name changed during request":
				if current.Spec.InitialPassword != "fixture-password" || current.Annotations[users.DirectoryUUIDAnnotation] != "" {
					t.Fatal("failed sync changed bootstrap state")
				}
			case "password changed during request":
				if current.Spec.InitialPassword != "new-fixture-password" || current.Annotations[users.DirectoryUUIDAnnotation] != "" {
					t.Fatal("sync erased the new bootstrap password")
				}
			}
		})
	}
}

type deleteDirectoryUserFunc func(context.Context, string, string) error

func (deleteDirectoryUserFunc) Create(context.Context, users.DirectoryCreateRequest) (users.DirectoryUser, error) {
	panic("unexpected user creation during deletion")
}

func (f deleteDirectoryUserFunc) Delete(ctx context.Context, username, uuid string) error {
	return f(ctx, username, uuid)
}

func TestUserDeletionKeepsFinalizerUntilDirectoryDeletionSucceeds(t *testing.T) {
	const directoryUUID = "cbca5394-5ae9-36f8-8d2d-86ba10327fe4"
	scheme := runtime.NewScheme()
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{
		Name: "alice", UID: "kubernetes-user-uid", DeletionTimestamp: &now,
		Finalizers:  []string{users.UserFinalizer},
		Annotations: map[string]string{users.DirectoryUUIDAnnotation: directoryUUID},
	}}
	store := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user).Build()
	directoryFailure := errors.New("directory unavailable")
	calls := 0
	controller := &UserController{
		Client:    store,
		apiReader: store,
		directory: deleteDirectoryUserFunc(func(_ context.Context, username, uuid string) error {
			calls++
			if username != user.Name || uuid != directoryUUID {
				t.Fatalf("unexpected directory deletion target: %s %s", username, uuid)
			}
			return directoryFailure
		}),
	}
	key := client.ObjectKeyFromObject(user)
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := controller.Reconcile(t.Context(), reconcile.Request{NamespacedName: key}); !errors.Is(err, directoryFailure) {
			t.Fatalf("expected directory failure to be returned on attempt %d, got %v", attempt, err)
		}
		if err := store.Get(t.Context(), key, user); err != nil {
			t.Fatal(err)
		}
		if len(user.Finalizers) != 1 || user.Finalizers[0] != users.UserFinalizer || calls != attempt {
			t.Fatalf("directory failure removed the finalizer or skipped retry")
		}
	}
}

func TestUserDeletionStopsBeforeCleanupWhenIdentityChanges(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := rbacv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{
		Name: "alice", UID: "old-user", DeletionTimestamp: &now,
		Finalizers: []string{users.UserFinalizer},
		Annotations: map[string]string{
			users.DirectoryUUIDAnnotation: "cbca5394-5ae9-36f8-8d2d-86ba10327fe4",
		},
	}}
	for _, scenario := range []string{"original disappeared", "new Kubernetes UID", "new directory UUID", "no longer deleting"} {
		t.Run(scenario, func(t *testing.T) {
			binding := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{
				Name: "alice-binding", Labels: map[string]string{iamv1alpha2.UserReferenceLabel: user.Name},
			}}
			store := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user, binding).Build()
			current := user.DeepCopy()
			switch scenario {
			case "new Kubernetes UID":
				current.UID = "new-user"
			case "new directory UUID":
				current.Annotations[users.DirectoryUUIDAnnotation] = "7d9c1f7f-09f5-4004-be6e-5f9227127911"
			case "no longer deleting":
				current.DeletionTimestamp = nil
			}
			latest := fake.NewClientBuilder().WithScheme(scheme)
			if scenario != "original disappeared" {
				latest.WithObjects(current)
			}
			controller := &UserController{Client: store, apiReader: store}
			called := false
			controller.directory = deleteDirectoryUserFunc(func(_ context.Context, _, _ string) error {
				called = true
				controller.apiReader = latest.Build()
				return nil
			})
			request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(user)}
			if _, err := controller.Reconcile(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			if !called {
				t.Fatal("expected identity to change after directory deletion")
			}
			if err := store.Get(t.Context(), client.ObjectKeyFromObject(binding), &rbacv1.ClusterRoleBinding{}); err != nil {
				t.Fatalf("cleanup removed a role binding after the original User changed: %v", err)
			}
		})
	}
}
