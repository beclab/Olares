package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	"github.com/beclab/Olares/framework/app-service/pkg/prometheus"

	"github.com/beclab/Olares/framework/app-service/pkg/users"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"

	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/beclab/api/users/reserved"
	"github.com/emicklei/go-restful/v3"
	"github.com/google/uuid"
	"github.com/pkg/errors"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	"k8s.io/klog/v2"
	"k8s.io/utils/pointer"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (h *Handler) userResourceStatus(req *restful.Request, resp *restful.Response) {
	username := req.PathParameter(ParamUserName)
	metrics, err := prometheus.GetCurUserResource(req.Request.Context(), username)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteAsJson(metrics)
}

func (h *Handler) curUserResource(req *restful.Request, resp *restful.Response) {
	username := req.Attribute(constants.UserContextAttribute).(string)
	metrics, err := prometheus.GetCurUserResource(req.Request.Context(), username)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteAsJson(metrics)
}

func (h *Handler) userInfo(req *restful.Request, resp *restful.Response) {
	username := req.Attribute(constants.UserContextAttribute).(string)
	gvr := schema.GroupVersionResource{
		Group:    "iam.kubesphere.io",
		Version:  "v1alpha2",
		Resource: "users",
	}
	client, err := dynamic.NewForConfig(h.kubeConfig)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	user, err := client.Resource(gvr).Get(req.Request.Context(), username, metav1.GetOptions{})
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	annotations := user.GetAnnotations()
	role := annotations["bytetrade.io/owner-role"]
	userInfo := map[string]string{
		"username": user.GetName(),
		"role":     role,
	}

	resp.WriteAsJson(userInfo)
}

type UserCreateRequest struct {
	Name        string `json:"name"`
	OwnerRole   string `json:"owner_role"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	Description string `json:"description"`
}

func (h *Handler) authorizeUserWrite(req *restful.Request, resp *restful.Response) (*iamv1alpha2.User, bool) {
	caller, ok := h.activeCaller(req, resp)
	if !ok {
		return nil, false
	}
	role := caller.Annotations[users.UserAnnotationOwnerRole]
	if role != "owner" && role != "admin" {
		api.HandleForbidden(resp, req, errors.New("user management requires an owner or admin"))
		return nil, false
	}
	return caller, true
}

func handleDirectoryUserError(req *restful.Request, resp *restful.Response, err error) {
	var status *users.DirectoryStatusError
	if errors.As(err, &status) {
		switch status.Status {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable:
			api.HandleError(resp, req, restful.NewError(status.Status, status.Error()))
			return
		}
	}
	api.HandleError(resp, req, restful.NewError(http.StatusBadGateway, "Authelia user API request failed"))
}

// The initial owner is provisioned during installation. Subsequent users
// cannot create another owner or delegate a role at their own privilege.
func canProvision(caller, requested string) bool {
	return caller == "owner" && (requested == "admin" || requested == "normal") || caller == "admin" && requested == "normal"
}

func (h *Handler) createUser(req *restful.Request, resp *restful.Response) {
	caller, allowed := h.authorizeUserWrite(req, resp)
	if !allowed {
		return
	}
	var userReq UserCreateRequest
	if err := req.ReadEntity(&userReq); err != nil {
		api.HandleBadRequest(resp, req, errors.New("invalid user create request"))
		return
	}
	username, _, _ := strings.Cut(userReq.Name, "@")
	if username == "" || len(userReq.Password) < 8 {
		api.HandleBadRequest(resp, req, errors.New("username and an initial password of at least 8 characters are required"))
		return
	}
	if userReq.OwnerRole != "admin" && userReq.OwnerRole != "normal" {
		api.HandleBadRequest(resp, req, errors.New("owner_role must be admin or normal"))
		return
	}
	if !canProvision(caller.Annotations[users.UserAnnotationOwnerRole], userReq.OwnerRole) {
		api.HandleForbidden(resp, req, errors.New("caller cannot provision this role"))
		return
	}
	if err := reserved.ValidateUsername(username); err != nil {
		api.HandleBadRequest(resp, req, fmt.Errorf("user create: %w", err))
		return
	}
	ctx := req.Request.Context()
	olaresName, err := utils.ResolveOlaresName(ctx, h.ctrlClient, userReq.Name)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	if userReq.Email == "" {
		userReq.Email = string(olaresName)
	}
	capacity, err := users.CheckClusterPodCapacity(ctx, h.ctrlClient)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	if !capacity {
		api.HandleBadRequest(resp, req, errors.New("insufficient cluster pod capacity to create a user"))
		return
	}
	user, err := h.userDirectory.Create(ctx, users.DirectoryCreateRequest{
		Source: users.DirectorySourceAppService, Username: username, OlaresName: string(olaresName), Email: userReq.Email,
		DisplayName: userReq.DisplayName, Role: userReq.OwnerRole, Creator: caller.Name, Password: userReq.Password,
	})
	if err != nil {
		handleDirectoryUserError(req, resp, err)
		return
	}
	resp.WriteAsJson(map[string]interface{}{
		"code": 200,
		"data": map[string]string{"name": user.Username, "uuid": user.UUID},
	})
}

func (h *Handler) deleteUser(req *restful.Request, resp *restful.Response) {
	caller, allowed := h.authorizeUserWrite(req, resp)
	if !allowed {
		return
	}
	username := req.PathParameter(ParamUserName)
	if username == "" {
		api.HandleBadRequest(resp, req, errors.New("user delete: no username provided"))
		return
	}
	ctx := req.Request.Context()
	expectedUUID := req.QueryParameter("uuid")
	if expectedUUID != "" {
		parsed, err := uuid.Parse(expectedUUID)
		if err != nil || parsed.String() != expectedUUID || parsed == uuid.Nil {
			api.HandleBadRequest(resp, req, errors.New("uuid must be a valid directory user UUID"))
			return
		}
	}
	var user iamv1alpha2.User
	crErr := h.identityReader.Get(ctx, types.NamespacedName{Name: username}, &user)
	if crErr != nil && !apierrors.IsNotFound(crErr) {
		api.HandleError(resp, req, crErr)
		return
	}
	crUUID := user.Annotations[users.DirectoryUUIDAnnotation]
	role := caller.Annotations[users.UserAnnotationOwnerRole]
	if username == caller.Name || (crErr == nil && !canProvision(role, user.Annotations[users.UserAnnotationOwnerRole])) {
		api.HandleForbidden(resp, req, errors.New("caller cannot delete this user"))
		return
	}
	if expectedUUID != "" && crUUID != "" && expectedUUID != crUUID {
		api.HandleConflict(resp, req, errors.New("directory user UUID changed"))
		return
	}
	directoryUser, err := h.userDirectory.Get(ctx, username)
	if err != nil {
		var status *users.DirectoryStatusError
		if errors.As(err, &status) && status.Status == http.StatusNotFound && crErr == nil {
			if !user.DeletionTimestamp.IsZero() && crUUID != "" && (expectedUUID == "" || expectedUUID == crUUID) {
				writeUserDeleteResponse(resp, username)
			} else {
				api.HandleConflict(resp, req, errors.New("directory user is pending synchronization or deletion"))
			}
			return
		}
		handleDirectoryUserError(req, resp, err)
		return
	}
	if !canProvision(role, directoryUser.Role) {
		api.HandleForbidden(resp, req, errors.New("caller cannot delete this user"))
		return
	}
	if crErr != nil || crUUID == "" || crUUID != directoryUser.UUID ||
		(expectedUUID != "" && expectedUUID != directoryUser.UUID) {
		api.HandleConflict(resp, req, errors.New("unable to match the User CR to the directory user"))
		return
	}
	if user.DeletionTimestamp.IsZero() && (user.Status.State == "Creating" || user.Status.State == "") {
		api.HandleConflict(resp, req, fmt.Errorf("user %s is being created", username))
		return
	}
	if user.DeletionTimestamp.IsZero() && user.Annotations[users.AnnotationUserDeleter] != caller.Name {
		original := user.DeepCopy()
		user.Annotations[users.AnnotationUserDeleter] = caller.Name
		if err := h.ctrlClient.Patch(ctx, &user, client.MergeFromWithOptions(original, client.MergeFromWithOptimisticLock{})); err != nil {
			api.HandleError(resp, req, err)
			return
		}
	}
	if err := h.userDirectory.Delete(ctx, username, directoryUser.UUID); err != nil {
		handleDirectoryUserError(req, resp, err)
		return
	}
	writeUserDeleteResponse(resp, username)
}

func writeUserDeleteResponse(resp *restful.Response, username string) {
	resp.WriteAsJson(map[string]interface{}{
		"code": 200,
		"data": map[string]string{"name": username},
	})
}

func (h *Handler) activeCaller(req *restful.Request, resp *restful.Response) (*iamv1alpha2.User, bool) {
	name, _ := req.Attribute(constants.UserContextAttribute).(string)
	identities := req.Request.Header.Values(constants.BflUserKey)
	owner, _ := req.Request.Context().Value(desktopIdentity{}).(string)
	if name == "" || strings.Contains(name, ",") ||
		!(len(identities) == 0 && owner == name || len(identities) == 1 && identities[0] == name) {
		api.HandleUnauthorized(resp, req, errors.New("missing user identity"))
		return nil, false
	}
	var caller iamv1alpha2.User
	if err := h.identityReader.Get(req.Request.Context(), types.NamespacedName{Name: name}, &caller); err != nil {
		if apierrors.IsNotFound(err) {
			api.HandleUnauthorized(resp, req, errors.New("unknown user identity"))
		} else {
			api.HandleError(resp, req, err)
		}
		return nil, false
	}
	if !caller.DeletionTimestamp.IsZero() {
		api.HandleForbidden(resp, req, errors.New("user is being deleted"))
		return nil, false
	}
	return &caller, true
}

// A direct detail or status lookup must not bypass the list visibility rule.
func (h *Handler) canReadUser(req *restful.Request, resp *restful.Response) bool {
	caller, ok := h.activeCaller(req, resp)
	if !ok {
		return false
	}
	role := caller.Annotations[users.UserAnnotationOwnerRole]
	if caller.Name == req.PathParameter(ParamUserName) || role == "admin" || role == "owner" {
		return true
	}
	api.HandleForbidden(resp, req, errors.New("caller cannot read this user"))
	return false
}

func (h *Handler) userStatus(req *restful.Request, resp *restful.Response) {
	h.writeUserStatus(req, resp, routecontrol.WizardReady)
}

func (h *Handler) writeUserStatus(req *restful.Request, resp *restful.Response, ready func(context.Context, client.Reader, string, string) bool) {
	if !h.canReadUser(req, resp) {
		return
	}

	username := req.PathParameter("user")
	if username == "" {
		api.HandleBadRequest(resp, req, errors.New("user status: no username provided"))
		return
	}

	ctx := req.Request.Context()
	key := types.NamespacedName{Name: username}
	var user iamv1alpha2.User
	err := h.ctrlClient.Get(ctx, key, &user)
	if apierrors.IsNotFound(err) {
		err = h.apiReader.Get(ctx, key, &user)
	}
	if apierrors.IsNotFound(err) {
		// A directory user is visible before the projector creates its User CR.
		_, err := h.userDirectory.GetIdentity(ctx, username)
		status, message := "Creating", "Waiting for the User CR to be projected"
		if err != nil {
			var directoryStatus *users.DirectoryStatusError
			if !errors.As(err, &directoryStatus) || directoryStatus.Status != http.StatusNotFound {
				handleDirectoryUserError(req, resp, err)
				return
			}
			status, message = "Deleted", fmt.Sprintf("user %s not exists", username)
		}
		resp.WriteAsJson(map[string]interface{}{
			"code": 200,
			"data": map[string]interface{}{
				"name":   username,
				"status": status,
			},
			"message": message,
		})
		return
	}
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	state := string(user.Status.State)
	var address string
	if state == "" {
		state = "Creating"
	} else if state == "Created" && !getWizardComplete(&user) {
		isEphemeral, zone, err := h.getUserDomainType(&user)
		if err != nil {
			api.HandleError(resp, req, err)
			return
		}
		if isEphemeral {
			host := fmt.Sprintf("wizard-%s.%s", username, zone)
			if _, managed := os.LookupEnv("TRAFFIC_ENTRY_UID"); !managed || ready(ctx, h.identityReader, username, host) {
				address = host
			} else {
				// Older Settings clients display the link immediately on Created.
				state = "Creating"
			}
		}
	}

	resp.WriteAsJson(map[string]interface{}{
		"code": 200,
		"data": map[string]interface{}{
			"name":        username,
			"status":      state,
			"wizardReady": address != "",
			"message":     user.Status.Reason,
			"address": map[string]string{
				"wizard": address,
			},
		},
		"message": user.Status.Reason,
	})
	return
}

func (h *Handler) getUserDomainType(user *iamv1alpha2.User) (bool, string, error) {
	zone := user.Annotations[users.UserAnnotationZoneKey]
	if zone != "" {
		return false, zone, nil
	}
	creatorUser, err := utils.FindOwnerUser(h.ctrlClient, user)
	if err != nil {
		klog.Error(err)
		return false, "", err
	}
	if v := creatorUser.Annotations[users.UserAnnotationZoneKey]; v != "" {
		return true, v, nil
	}

	return false, "", nil
}

func (h *Handler) handleUsers(req *restful.Request, resp *restful.Response) {
	caller, ok := h.activeCaller(req, resp)
	if !ok {
		return
	}
	ctx := req.Request.Context()
	visible := []iamv1alpha2.User{*caller}
	role := caller.Annotations[users.UserAnnotationOwnerRole]
	if role == "owner" || role == "admin" {
		var userList iamv1alpha2.UserList
		if err := h.ctrlClient.List(ctx, &userList); err != nil {
			api.HandleError(resp, req, err)
			return
		}
		visible = userList.Items
	}
	userInfo := make([]UserInfo, 0, len(visible))
	for _, user := range visible {
		var roles []string
		roles = []string{user.Annotations[users.UserAnnotationOwnerRole]}
		u := UserInfo{
			UID:               string(user.UID),
			Name:              user.Name,
			DisplayName:       user.Spec.DisplayName,
			Description:       user.Spec.Description,
			Email:             user.Spec.Email,
			State:             string(user.Status.State),
			CreationTimestamp: user.CreationTimestamp.Unix(),
			Roles:             roles,
			Avatar:            "",
		}

		if terminusName, ok := user.Annotations[users.UserAnnotationTerminusNameKey]; ok {
			u.TerminusName = terminusName
		}

		if avatar, ok := user.Annotations[users.UserAvatar]; ok {
			u.Avatar = avatar
		}

		if user.Status.LastLoginTime != nil {
			u.LastLoginTime = pointer.Int64(user.Status.LastLoginTime.Unix())
		}
		if zone, ok := user.Annotations[users.UserAnnotationZoneKey]; ok {
			u.Zone = zone
		}

		u.WizardComplete = getWizardComplete(&user)
		userInfo = append(userInfo, u)
	}
	resp.WriteAsJson(NewListResult(userInfo))
}

func (h *Handler) handleUser(req *restful.Request, resp *restful.Response) {
	if !h.canReadUser(req, resp) {
		return
	}

	username := req.PathParameter(ParamUserName)

	var user iamv1alpha2.User
	err := h.ctrlClient.Get(req.Request.Context(), types.NamespacedName{Name: username}, &user)
	if err != nil {
		if apierrors.IsNotFound(err) {
			api.HandleNotFound(resp, req, fmt.Errorf("user %s not found", username))
			return
		}
		api.HandleError(resp, req, err)

		return
	}
	roles := []string{user.Annotations[users.UserAnnotationOwnerRole]}

	u := UserInfo{
		UID:               string(user.UID),
		UUID:              user.Annotations[users.DirectoryUUIDAnnotation],
		Name:              user.Name,
		DisplayName:       user.Spec.DisplayName,
		Description:       user.Spec.Description,
		Email:             user.Spec.Email,
		State:             string(user.Status.State),
		CreationTimestamp: user.CreationTimestamp.Unix(),
	}

	if terminusName, ok := user.Annotations[users.UserAnnotationTerminusNameKey]; ok {
		u.TerminusName = terminusName
	}

	if avatar, ok := user.Annotations[users.UserAvatar]; ok {
		u.Avatar = avatar
	}

	if user.Status.LastLoginTime != nil {
		u.LastLoginTime = pointer.Int64(user.Status.LastLoginTime.Unix())
	}
	u.Roles = roles

	u.WizardComplete = getWizardComplete(&user)
	resp.WriteAsJson(map[string]interface{}{
		"code": 200,
		"data": u,
	})

}

func (h *Handler) getRolesByUserName(ctx context.Context, name string) ([]string, error) {
	var globalRoleBindingList iamv1alpha2.GlobalRoleBindingList
	err := h.ctrlClient.List(ctx, &globalRoleBindingList)
	if err != nil {
		return nil, err
	}

	var roles = sets.NewString()

	for _, binding := range globalRoleBindingList.Items {
		for _, subject := range binding.Subjects {
			if subject.Name == name {
				roles.Insert(binding.RoleRef.Name)
			}
		}
	}
	return roles.List(), nil
}

func getWizardComplete(user *iamv1alpha2.User) bool {
	if user == nil {
		return false
	}
	if wizardStatus, ok := user.Annotations["bytetrade.io/wizard-status"]; ok {
		if wizardStatus == "completed" || wizardStatus == "wait_reset_password" {
			return true
		}
	}
	return false
}

type UserInfo struct {
	UID               string `json:"uid"`
	UUID              string `json:"uuid,omitempty"`
	Name              string `json:"name"`
	DisplayName       string `json:"display_name"`
	Description       string `json:"description"`
	Email             string `json:"email"`
	State             string `json:"state"`
	LastLoginTime     *int64 `json:"last_login_time"`
	CreationTimestamp int64  `json:"creation_timestamp"`
	Avatar            string `json:"avatar"`
	Zone              string `json:"zone"`

	TerminusName   string `json:"terminusName"`
	WizardComplete bool   `json:"wizard_complete"`

	Roles []string `json:"roles"`
}
