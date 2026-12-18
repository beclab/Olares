package admission

import (
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/users"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/google/uuid"
	admissionv1 "k8s.io/api/admission/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	userProjectorIdentity = "system:serviceaccount:os-platform:lldap-projector"
	appServiceIdentity    = "system:serviceaccount:os-framework:app-service"
	olaresCLIIdentity     = "system:serviceaccount:os-framework:olares-cli-sa"
)

func rejectUserChange(req *admissionv1.AdmissionRequest, reason string) *admissionv1.AdmissionResponse {
	return &admissionv1.AdmissionResponse{
		UID: req.UID,
		Result: &metav1.Status{
			Code: 403, Reason: metav1.StatusReasonForbidden, Message: reason,
		},
	}
}

func isDirectoryUser(user *iamv1alpha2.User) bool {
	return user.Annotations[users.DirectoryUUIDAnnotation] != "" ||
		user.Annotations[users.UserAnnotationSyncedToLldapKeyy] == "true"
}

func validDirectoryUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func userCreateDenial(req *admissionv1.AdmissionRequest, user *iamv1alpha2.User) string {
	if user.Annotations[users.AnnotationUserDeleter] != "" || slices.Contains(user.Finalizers, users.UserFinalizer) {
		return "app-service adds user controller metadata after creation"
	}
	if req.UserInfo.Username == userProjectorIdentity {
		if !validDirectoryUUID(user.Annotations[users.DirectoryUUIDAnnotation]) || user.Spec.InitialPassword != "" {
			return "projected users require a directory UUID and cannot carry an initial password"
		}
		return ""
	}
	if isDirectoryUser(user) {
		return "only the directory projector can create a linked User CR"
	}
	if user.Annotations[users.UserAnnotationSyncToLldapKey] == "true" &&
		len(user.Spec.InitialPassword) >= 8 &&
		(req.UserInfo.Username == olaresCLIIdentity || slices.Contains(req.UserInfo.Groups, "system:masters")) {
		return ""
	}
	return "create users through the user API or the trusted bootstrap flow"
}

func userUpdateDenial(actor string, old, user *iamv1alpha2.User) string {
	projector, appService := actor == userProjectorIdentity, actor == appServiceIdentity
	if name := old.Annotations[users.UserAnnotationTerminusNameKey]; name != "" && name != user.Annotations[users.UserAnnotationTerminusNameKey] {
		return "Olares ID cannot be changed or removed once set"
	}
	for _, key := range []string{users.UserAnnotationOwnerRole, users.AnnotationUserCreator} {
		if user.Annotations[key] != old.Annotations[key] && !projector {
			return "only the directory projector can change " + key
		}
	}
	for _, key := range []string{"iam.kubesphere.io/globalrole", "iam.kubesphere.io/user-provider"} {
		if user.Annotations[key] != old.Annotations[key] {
			return "directory user permission metadata is fixed at creation"
		}
	}
	if !projector && (user.Spec.Email != old.Spec.Email || user.Spec.DisplayName != old.Spec.DisplayName ||
		!slices.Equal(user.Spec.Groups, old.Spec.Groups)) {
		return "only the directory projector can change email, display name or directory groups"
	}

	syncing := old.Annotations[users.UserAnnotationSyncToLldapKey] == "true" &&
		user.Annotations[users.UserAnnotationSyncedToLldapKeyy] == "true" && user.Spec.InitialPassword == ""
	oldUUID, newUUID := old.Annotations[users.DirectoryUUIDAnnotation], user.Annotations[users.DirectoryUUIDAnnotation]
	if oldUUID != newUUID && (oldUUID != "" || !validDirectoryUUID(newUUID) || (!projector && !(appService && syncing))) {
		return "directory UUID can only be set while linking the user"
	}
	if user.Annotations[users.UserAnnotationSyncToLldapKey] != old.Annotations[users.UserAnnotationSyncToLldapKey] {
		return "the directory bootstrap flag is fixed at creation"
	}
	if user.Annotations[users.UserAnnotationSyncedToLldapKeyy] != old.Annotations[users.UserAnnotationSyncedToLldapKeyy] &&
		(!appService || !syncing || !validDirectoryUUID(newUUID)) {
		return "only app-service can mark directory bootstrap as complete"
	}
	if user.Spec.InitialPassword != old.Spec.InitialPassword && !(appService && syncing && validDirectoryUUID(newUUID)) {
		return "only app-service can clear the initial password after directory bootstrap"
	}
	finalizerChanged := slices.Contains(user.Finalizers, users.UserFinalizer) != slices.Contains(old.Finalizers, users.UserFinalizer)
	if !appService && (finalizerChanged || !apiequality.Semantic.DeepEqual(old.Status, user.Status) ||
		user.Annotations[users.AnnotationUserDeleter] != old.Annotations[users.AnnotationUserDeleter]) {
		return "only app-service can change the user controller status, finalizer or deleter"
	}
	if actor != "system:serviceaccount:user-space-"+user.Name+":bytetrade-controller" {
		for _, key := range bflUserAnnotations {
			if user.Annotations[key] != old.Annotations[key] {
				return "only the user's BFL can change " + key
			}
		}
	}
	return ""
}

var bflUserAnnotations = []string{
	users.UserAnnotationTerminusNameKey, users.UserAnnotationZoneKey, users.UserAnnotationIsEphemeral,
	users.UserAnnotationLanguage, users.UserAnnotationLocation, users.UserAnnotationTimezone, users.UserAnnotationTheme,
	users.UserLauncherAuthPolicy, users.UserLauncherAccessLevel, users.UserAvatar,
	"bytetrade.io/launcher-allow-cidr", "bytetrade.io/deny-all", "bytetrade.io/wizard-status", "bytetrade.io/wizard-error",
	"bytetrade.io/login-background", "bytetrade.io/login-background-style", "bytetrade.io/local-domain-ip",
	"bytetrade.io/public-domain-ip", "bytetrade.io/local-domain-dns-record", "bytetrade.io/reverse-proxy-type",
	"bytetrade.io/user-did", "bytetrade.io/jws-token-signature",
}
