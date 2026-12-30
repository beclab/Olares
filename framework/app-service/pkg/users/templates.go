package users

import (
	"fmt"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CanManageRole is the common hierarchy for provisioning, deletion and
// administrative password resets. Self-service has separate authentication.
func CanManageRole(caller, requested string) bool {
	return caller == "owner" && (requested == "admin" || requested == "normal") || caller == "admin" && requested == "normal"
}

type UserCreateOption struct {
	Name         string
	OwnerRole    string
	DisplayName  string
	Email        string
	Password     string
	Description  string
	TerminusName string
}

var (
	AnnotationGroup       = "bytetrade.io"
	AnnotationUserCreator = "bytetrade.io/creator"
	AnnotationUserDeleter = "bytetrade.io/deleter"
	UserFinalizer         = "finalizers.bytetrade.io/users"

	UserAnnotationTerminusNameKey = fmt.Sprintf("%s/terminus-name", AnnotationGroup)
	UserAvatar                    = fmt.Sprintf("%s/avatar", AnnotationGroup)

	UserAnnotationZoneKey = fmt.Sprintf("%s/zone", AnnotationGroup)

	UserAnnotationUninitialized = fmt.Sprintf("%s/uninitialized", AnnotationGroup)

	UserAnnotationOwnerRole = fmt.Sprintf("%s/owner-role", AnnotationGroup)

	UserAnnotationIsEphemeral = fmt.Sprintf("%s/is-ephemeral", AnnotationGroup)

	// Locale preferences set during activation / via the locale settings page.
	// These act as the source of truth for the matching OLARES_USER_* envs,
	// which UserEnvSyncController keeps in sync one-way.
	UserAnnotationLanguage = fmt.Sprintf("%s/language", AnnotationGroup)
	UserAnnotationLocation = fmt.Sprintf("%s/location", AnnotationGroup)
	UserAnnotationTimezone = fmt.Sprintf("%s/timezone", AnnotationGroup)
	UserAnnotationTheme    = fmt.Sprintf("%s/theme", AnnotationGroup)

	EnableSSLTaskResultAnnotationKey = fmt.Sprintf("%s/task-enable-ssl", AnnotationGroup)
	UserLauncherAuthPolicy           = fmt.Sprintf("%s/launcher-auth-policy", AnnotationGroup)
	UserLauncherAccessLevel          = fmt.Sprintf("%s/launcher-access-level", AnnotationGroup)
	UserAnnotationSyncToLldapKey     = "iam.kubesphere.io/sync-to-lldap"
	UserAnnotationSyncedToLldapKeyy  = "iam.kubesphere.io/synced-to-lldap"
)

func NewUserAndGlobalRoleBinding(u *UserCreateOption) (*iamv1alpha2.User, *iamv1alpha2.GlobalRoleBinding) {
	user := iamv1alpha2.User{
		TypeMeta: metav1.TypeMeta{
			APIVersion: iamv1alpha2.SchemeGroupVersion.String(),
			Kind:       iamv1alpha2.ResourceKindUser,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: u.Name,
			Annotations: map[string]string{
				"iam.kubesphere.io/uninitialized": "true",
				// TODO:hys
				AnnotationUserCreator:               "cli",
				UserAnnotationUninitialized:         "true",
				UserAnnotationOwnerRole:             u.OwnerRole,
				UserAnnotationIsEphemeral:           "true", // add is-ephemeral flag, 'true' it means need temporary domain
				UserAnnotationTerminusNameKey:       u.TerminusName,
				UserLauncherAuthPolicy:              "two_factor",
				UserLauncherAccessLevel:             "1",
				"iam.kubesphere.io/sync-to-lldap":   "true",
				"iam.kubesphere.io/synced-to-lldap": "false",
			},
		},
		Spec: iamv1alpha2.UserSpec{
			DisplayName: u.DisplayName,
			Email:       u.Email,
			//EncryptedPassword: u.Password,
			InitialPassword: u.Password,
			Description:     u.Description,
		},
		Status: iamv1alpha2.UserStatus{
			State: iamv1alpha2.UserActive,
		},
	}

	globalRoleBinding := iamv1alpha2.GlobalRoleBinding{
		TypeMeta: metav1.TypeMeta{
			APIVersion: iamv1alpha2.SchemeGroupVersion.String(),
			Kind:       iamv1alpha2.ResourceKindGlobalRoleBinding,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: u.Name,
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: iamv1alpha2.SchemeGroupVersion.String(),
			Kind:     iamv1alpha2.ResourceKindGlobalRole,
			Name:     u.OwnerRole,
		},
		Subjects: []rbacv1.Subject{
			{
				APIGroup: iamv1alpha2.SchemeGroupVersion.String(),
				Kind:     iamv1alpha2.ResourceKindUser,
				Name:     u.Name,
			},
		},
	}

	return &user, &globalRoleBinding

}
