package admission

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/users"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/google/uuid"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const testDirectoryUUID = "70fdc7c7-b099-3a9f-a0ce-916a88690cee"
const deployedAppServiceIdentity = "system:serviceaccount:os-framework:app-service"

func TestUserCreateDirectoryMarkerRequiresProjector(t *testing.T) {
	user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
		users.DirectoryUUIDAnnotation: testDirectoryUUID,
	}}}
	req := &admissionv1.AdmissionRequest{UserInfo: authenticationv1.UserInfo{
		Username: "operator", Groups: []string{"system:masters"},
	}}
	if reason := userCreateDenial(req, user); reason == "" {
		t.Fatal("untrusted create could self-assert a directory UUID")
	}
	req.UserInfo.Username = userProjectorIdentity
	if reason := userCreateDenial(req, user); reason != "" {
		t.Fatal(reason)
	}
	delete(user.Annotations, users.DirectoryUUIDAnnotation)
	user.Annotations[users.UserAnnotationSyncToLldapKey] = "true"
	user.Spec.InitialPassword = "bootstrap-password"
	req.UserInfo.Username = "operator"
	if reason := userCreateDenial(req, user); reason != "" {
		t.Fatal(reason)
	}
}

func TestUserUpdateFieldOwnership(t *testing.T) {
	bootstrap := &iamv1alpha2.User{
		ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{users.UserAnnotationSyncToLldapKey: "true"}},
		Spec:       iamv1alpha2.UserSpec{InitialPassword: "bootstrap-password"},
	}
	for _, tc := range []struct {
		name, actor string
		change      func(*iamv1alpha2.User)
		wantAllowed bool
	}{
		{"projector writes directory data", userProjectorIdentity, func(user *iamv1alpha2.User) {
			user.Spec.Email = "alice@example.org"
			user.Annotations[users.UserAnnotationOwnerRole] = "normal"
			user.Annotations[users.DirectoryUUIDAnnotation] = testDirectoryUUID
		}, true},
		{"app-service completes bootstrap", deployedAppServiceIdentity, func(user *iamv1alpha2.User) {
			user.Annotations[users.DirectoryUUIDAnnotation] = testDirectoryUUID
			user.Annotations[users.UserAnnotationSyncedToLldapKeyy] = "true"
			user.Spec.InitialPassword = ""
		}, true},
		{"runtime annotations remain writable", "system:serviceaccount:user-space-alice:bytetrade-controller", func(user *iamv1alpha2.User) {
			user.Annotations[users.UserAnnotationZoneKey] = "example.org"
		}, true},
		{"other BFL cannot change Launcher policy", "system:serviceaccount:user-space-bob:bytetrade-controller", func(user *iamv1alpha2.User) {
			user.Annotations[users.UserLauncherAuthPolicy] = "one_factor"
		}, false},
		{"other identities cannot change role", "bfl", func(user *iamv1alpha2.User) {
			user.Annotations[users.UserAnnotationOwnerRole] = "owner"
		}, false},
		{"other identities cannot write UUID", "bfl", func(user *iamv1alpha2.User) {
			user.Annotations[users.DirectoryUUIDAnnotation] = testDirectoryUUID
		}, false},
		{"projector cannot remove app-service finalizer", userProjectorIdentity, func(user *iamv1alpha2.User) {
			user.Finalizers = nil
		}, false},
		{"app-service can remove its finalizer", deployedAppServiceIdentity, func(user *iamv1alpha2.User) {
			user.Finalizers = nil
		}, true},
		{"legacy app-service identity cannot remove the finalizer", "system:serviceaccount:os-framework:app-service-runtime", func(user *iamv1alpha2.User) {
			user.Finalizers = nil
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := bootstrap.DeepCopy()
			old.Finalizers = []string{users.UserFinalizer}
			next := old.DeepCopy()
			tc.change(next)
			if reason := userUpdateDenial(tc.actor, old, next); (reason == "") != tc.wantAllowed {
				t.Fatalf("allowed=%v, reason=%q", reason == "", reason)
			}
		})
	}
}

func TestUserUpdateOlaresID(t *testing.T) {
	const bfl = "system:serviceaccount:user-space-alice:bytetrade-controller"
	const original = "alice@olares.example"
	const replacement = "alice@other.example"
	key := users.UserAnnotationTerminusNameKey

	for _, tc := range []struct {
		name, actor, oldName, newName string
		remove, allowed               bool
	}{
		{name: "initial binding", actor: bfl, newName: original, allowed: true},
		{name: "other BFL cannot bind", actor: "system:serviceaccount:user-space-bob:bytetrade-controller", newName: original},
		{name: "BFL cannot change existing ID", actor: bfl, oldName: original, newName: replacement},
		{name: "BFL cannot clear existing ID", actor: bfl, oldName: original},
		{name: "BFL cannot remove existing ID", actor: bfl, oldName: original, remove: true},
		{name: "projector cannot change existing ID", actor: userProjectorIdentity, oldName: original, newName: replacement},
		{name: "zone update keeps existing ID", actor: bfl, oldName: original, newName: original, allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{}}}
			if tc.oldName != "" {
				old.Annotations[key] = tc.oldName
			}
			next := old.DeepCopy()
			if tc.remove {
				delete(next.Annotations, key)
			} else {
				next.Annotations[key] = tc.newName
			}
			if tc.actor == bfl {
				next.Annotations[users.UserAnnotationZoneKey] = "alice.olares.example"
			}
			if reason := userUpdateDenial(tc.actor, old, next); (reason == "") != tc.allowed {
				t.Fatalf("allowed=%v, reason=%q", reason == "", reason)
			}
		})
	}
}

func TestDirectoryUserDeletionAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, actor, role, synced, directoryUUID string
		finalizer, allowed                       bool
	}{
		{"Kubernetes authorized deletion", "kubectl-user", "normal", "true", testDirectoryUUID, true, true},
		{"projector deletion", userProjectorIdentity, "normal", "true", testDirectoryUUID, true, true},
		{"owner protected", userProjectorIdentity, "owner", "true", testDirectoryUUID, true, false},
		{"unlinked directory user", "kubectl-user", "normal", "true", "", true, false},
		{"missing finalizer", "kubectl-user", "normal", "true", testDirectoryUUID, false, false},
		{"non-directory user", "kubectl-user", "normal", "false", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{
				users.UserAnnotationSyncedToLldapKeyy: tc.synced, users.UserAnnotationOwnerRole: tc.role,
				users.DirectoryUUIDAnnotation: tc.directoryUUID,
			}}}
			if tc.finalizer {
				user.Finalizers = []string{users.UserFinalizer}
			}
			raw, err := json.Marshal(user)
			if err != nil {
				t.Fatal(err)
			}
			h := &Handler{}
			result := h.validateUser(t.Context(), &admissionv1.AdmissionRequest{
				Operation: admissionv1.Delete, UserInfo: authenticationv1.UserInfo{Username: tc.actor},
				OldObject: runtime.RawExtension{Raw: raw},
			}, uuid.New())
			if result.Allowed != tc.allowed {
				t.Fatalf("unexpected admission decision: %+v", result)
			}
		})
	}
}
