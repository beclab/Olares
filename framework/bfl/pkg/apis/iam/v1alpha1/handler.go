package v1alpha1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"bytetrade.io/web3os/bfl/internal/log"
	"bytetrade.io/web3os/bfl/pkg/api"
	"bytetrade.io/web3os/bfl/pkg/api/response"
	"bytetrade.io/web3os/bfl/pkg/apiserver/runtime"
	app_service "bytetrade.io/web3os/bfl/pkg/app_service/v1"
	"bytetrade.io/web3os/bfl/pkg/constants"
	"bytetrade.io/web3os/bfl/pkg/utils/httpclient"
	iamV1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/emicklei/go-restful/v3"
	"github.com/pkg/errors"
	"go.uber.org/atomic"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/pointer"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	kubeSphereAPIToken = "/oauth/token"

	kubeSphereAPILogout = "/oauth/logout"
)

var defaultGlobalRoles = []string{
	constants.RoleOwner,
	// "platform-regular",    useless role
	// "users-manager",
	constants.RoleAdmin,
	constants.RoleOwner,
}

type Handler struct {
	userCreatingCount *atomic.Int32
	ctrlClient        client.Client
	auth              *http.Client
}

func New(ctrlClient client.Client) *Handler {
	return &Handler{
		userCreatingCount: &atomic.Int32{},
		ctrlClient:        ctrlClient,
		auth:              &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{IdleConnTimeout: 90 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (h *Handler) getRolesByUserName(ctx context.Context, name string) ([]string, error) {
	var globalRoleBindings iamV1alpha2.GlobalRoleBindingList
	err := h.ctrlClient.List(ctx, &globalRoleBindings)
	if err != nil {
		return nil, err
	}

	var roles = sets.NewString()

	for _, binding := range globalRoleBindings.Items {
		for _, subject := range binding.Subjects {
			if subject.Name == name {
				roles.Insert(binding.RoleRef.Name)
			}
		}
	}
	return roles.List(), nil
}

func (h *Handler) listUsers(ctx context.Context) ([]iamV1alpha2.User, error) {
	var users iamV1alpha2.UserList
	err := h.ctrlClient.List(ctx, &users)
	if err != nil {
		return nil, err
	}

	return users.Items, nil
}

func (h *Handler) handleListUsers(req *restful.Request, resp *restful.Response) {
	users, err := h.listUsers(req.Request.Context())
	if err != nil {
		if apierrors.IsNotFound(err) {
			response.Success(resp, []any{})
			return
		}
		response.HandleError(resp, errors.Errorf("list users: %v", err))
		return
	}

	usersInfo := make([]UserInfo, 0)

	for _, user := range users {
		var roles []string

		roles, err = h.getRolesByUserName(req.Request.Context(), user.Name)
		if err != nil {
			break
		}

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
		// terminus name
		if terminusName, ok := user.Annotations[constants.UserAnnotationTerminusNameKey]; ok {
			u.TerminusName = terminusName
		}

		if avatar, ok := user.Annotations[constants.UserAvatar]; ok {
			u.Avatar = avatar
		}

		if memoryLimit, ok := user.Annotations[constants.UserAnnotationLimitsMemoryKey]; ok {
			u.MemoryLimit = memoryLimit
		}
		if cpuLimit, ok := user.Annotations[constants.UserAnnotationLimitsCpuKey]; ok {
			u.CpuLimit = cpuLimit
		}

		if user.Status.LastLoginTime != nil {
			u.LastLoginTime = pointer.Int64(user.Status.LastLoginTime.Unix())
		}

		if status := user.Annotations[constants.UserTerminusWizardStatus]; status == string(constants.Completed) || status == string(constants.WaitResetPassword) {
			u.WizardComplete = true
		}

		usersInfo = append(usersInfo, u)
	}

	if err != nil {
		response.HandleError(resp, errors.Errorf("list users: %v", err))
		return
	}

	response.Success(resp, api.NewListResult(usersInfo))
}

func (h *Handler) handleListUserRoles(_ *restful.Request, resp *restful.Response) {
	response.Success(resp, api.NewListResult(defaultGlobalRoles))
}

func (h *Handler) handleResetUserPassword(req *restful.Request, resp *restful.Response) {
	var passwordReset PasswordReset
	if err := req.ReadEntity(&passwordReset); err != nil {
		response.HandleBadRequest(resp, errors.New("invalid password reset body"))
		return
	}
	userName := req.PathParameter("user")
	tokens := req.Request.Header.Values(constants.UserAuthorizationTokenKey)
	if os.Getenv("OLARES_MESH_NAMESPACE") != "os-mesh" || len(tokens) != 1 || strings.TrimSpace(tokens[0]) == "" || strings.ContainsAny(tokens[0], ",\r\n") ||
		userName != constants.Username || constants.Namespace != "user-space-"+userName || len(validation.IsDNS1123Label(constants.Namespace)) != 0 || len(validation.IsDNS1123Label(userName)) != 0 {
		response.HandleForbidden(resp, errors.New("invalid password reset identity"))
		return
	}
	if passwordReset.Password == "" || passwordReset.Password == passwordReset.CurrentPassword {
		response.HandleBadRequest(resp, errors.New("a different non-empty password is required"))
		return
	}
	if err := h.resetPassword(req.Request.Context(), userName, tokens[0], passwordReset); err != nil {
		response.HandleError(resp, err)
		return
	}
	response.SuccessNoData(resp)
}

// The tenant and target are bound before sending the credential. Never replay a
// password change if a later Kubernetes update fails.
func (h *Handler) resetPassword(ctx context.Context, owner, token string, password PasswordReset) error {
	var user iamV1alpha2.User
	if err := h.ctrlClient.Get(ctx, client.ObjectKey{Name: owner}, &user); err != nil || user.DeletionTimestamp != nil {
		return errors.New("password reset account unavailable")
	}
	body, err := json.Marshal(password)
	if err != nil {
		return errors.New("invalid password reset data")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://authelia-backend.os-framework:9091/api/reset/"+owner+"/password", bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid password reset request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(constants.UserAuthorizationTokenKey, token)
	req.Header.Set(constants.HeaderBflUserKey, owner)
	req.Header.Set("l5d-require-id", "authelia-backend.os-framework.serviceaccount.identity.os-mesh.cluster.local")
	res, err := h.auth.Do(req)
	if err != nil {
		return errors.New("password reset service unavailable")
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New("password change rejected")
	}
	if user.Annotations[constants.UserTerminusWizardStatus] == string(constants.Completed) {
		return nil
	}

	// The password change invalidates the session. Limit cleanup to the
	// recorded tenant and the exact Deployment observed after acceptance.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var current iamV1alpha2.User
		if err := h.ctrlClient.Get(cleanup, client.ObjectKeyFromObject(&user), &current); err != nil {
			return err
		}
		if current.UID != user.UID || current.DeletionTimestamp != nil || current.Annotations[constants.UserTerminusWizardStatus] != user.Annotations[constants.UserTerminusWizardStatus] {
			return errors.New("wizard ownership or state changed")
		}
		if current.Annotations == nil {
			current.Annotations = make(map[string]string)
		}
		current.Annotations[constants.UserTerminusWizardStatus] = string(constants.Completed)
		return h.ctrlClient.Update(cleanup, &current)
	})
	if err != nil {
		return errors.New("password changed but wizard status was not saved")
	}
	var wizard appsv1.Deployment
	key := client.ObjectKey{Namespace: "user-space-" + owner, Name: "wizard"}
	err = h.ctrlClient.Get(cleanup, key, &wizard)
	if err == nil {
		err = h.ctrlClient.Delete(cleanup, &wizard, client.Preconditions{UID: &wizard.UID, ResourceVersion: &wizard.ResourceVersion})
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return errors.New("password changed but wizard cleanup failed")
	}
	return nil
}

func RequestToken(token string, data map[string]string) (*TokenResponse, int, error) {
	c := httpclient.New(&httpclient.Option{
		Debug:   true,
		Timeout: 30 * time.Second},
	)

	if token != "" {
		c.Header.Add("Authorization", fmt.Sprintf("Bearer %s", token))
	}

	c.SetFormData(data)

	_url := fmt.Sprintf("%s://%s%s", constants.KubeSphereAPIScheme, constants.KubeSphereAPIHost, kubeSphereAPIToken)
	respToken, err := c.R().Post(_url)
	if err != nil {
		return nil, -1, err
	}

	respBytes := respToken.Body()

	log.Debugw("request token", "requestUrl", _url,
		"requestHeader", c.Header,
		"requestData", data,
		"responseCode", respToken.StatusCode(),
		"responseBody", string(respBytes))

	if respToken.StatusCode() != http.StatusOK {
		var e KubesphereError
		if err := json.Unmarshal(respBytes, &e); err == nil && e.Error != "" {
			return nil, respToken.StatusCode(), errors.Errorf("%s, %s", e.Error, e.ErrorDescription)
		}
		return nil, respToken.StatusCode(), errors.Errorf("request kubesphere api err: %v", http.StatusText(respToken.StatusCode()))
	}

	var t TokenResponse
	if err = json.Unmarshal(respBytes, &t); err == nil {
		if t.AccessToken == "" {
			return nil, -1, errors.New("got empty access token")
		}

		claims, err := runtime.ParseToken(t.AccessToken)
		if err != nil {
			return nil, -1, errors.Errorf("parse access token err: %v", err)
		}
		if claims.ExpiresAt != nil {
			t.ExpiresAt = claims.ExpiresAt.Unix()
		}
		return &t, 200, nil
	}
	return nil, -1, err
}

func (h *Handler) handleGetUserMetrics(req *restful.Request, resp *restful.Response) {
	user := req.PathParameter("user")
	token := req.HeaderParameter(constants.UserAuthorizationTokenKey)
	appServiceClient := app_service.NewAppServiceClient()

	r, err := appServiceClient.GetUserMetrics(user, token)
	if err != nil {
		response.HandleError(resp, err)
	}
	resp.WriteAsJson(r)
}
