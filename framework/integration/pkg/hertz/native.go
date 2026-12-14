package hertz

import (
	"context"
	"k8s.io/apimachinery/pkg/util/validation"
	"net/http"
	"strings"
	"time"

	"integration/pkg/hertz/biz/handler/api/account"
	"integration/pkg/hertz/biz/handler/api/cookie"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	authn "k8s.io/api/authentication/v1"
	authz "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	authnclient "k8s.io/client-go/kubernetes/typed/authentication/v1"
	authzclient "k8s.io/client-go/kubernetes/typed/authorization/v1"
	"k8s.io/client-go/rest"
)

type reviewer struct {
	tokens authnclient.TokenReviewInterface
	access authzclient.SubjectAccessReviewInterface
}

func inClusterReviewer() (*reviewer, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	config.Timeout = 5 * time.Second
	return newReviewer(config)
}

func newReviewer(config *rest.Config) (*reviewer, error) {
	tokens, err := authnclient.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	access, err := authzclient.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	return &reviewer{tokens.TokenReviews(), access.SubjectAccessReviews()}, nil
}

// Each path has a fixed purpose. The peer selects the expected principal;
// the TokenReview proves possession and the access review honors revocation.
func (r reviewer) authorize(ctx context.Context, path, peer, bearer string) int {
	expected := ""
	if suffix, ok := strings.CutPrefix(path, "/native/tenant/"); ok {
		tenant, operation, found := strings.Cut(suffix, "/")
		if !found || len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 {
			return http.StatusForbidden
		}
		switch {
		case operation == "space-account" && peer == "bytetrade-controller.user-space-"+tenant+".serviceaccount.identity.os-mesh.cluster.local":
			expected = "system:serviceaccount:user-space-" + tenant + ":bytetrade-controller"
		case operation == "backup-password" && peer == "backup-cluster-view.os-framework.serviceaccount.identity.os-mesh.cluster.local":
			expected = "system:serviceaccount:user-space-" + tenant + ":backup-password-reader"
		default:
			return http.StatusForbidden
		}
	} else {
		var accounts []string
		switch path {
		case "/native/api/account/list", "/native/api/account/retrieve":
			accounts = []string{"files-server", "backup-cluster-view"}
		case "/native/api/cookie/retrieve":
			accounts = []string{"download-cluster-view"}
		default:
			return http.StatusForbidden
		}
		for _, sa := range accounts {
			if peer == sa+".os-framework.serviceaccount.identity.os-mesh.cluster.local" {
				expected = "system:serviceaccount:os-framework:" + sa
				break
			}
		}
	}
	if expected == "" {
		return http.StatusForbidden
	}
	token, ok := strings.CutPrefix(bearer, "Bearer ")
	if !ok || token == "" || strings.ContainsAny(token, " \t\r\n,") {
		return http.StatusUnauthorized
	}
	review, err := r.tokens.Create(ctx, &authn.TokenReview{Spec: authn.TokenReviewSpec{Token: token}}, metav1.CreateOptions{})
	if err != nil || review == nil || review.Status.Error != "" {
		return http.StatusServiceUnavailable
	}
	if !review.Status.Authenticated || review.Status.User.Username != expected {
		return http.StatusForbidden
	}
	user := review.Status.User
	access, err := r.access.Create(ctx, &authz.SubjectAccessReview{Spec: authz.SubjectAccessReviewSpec{
		User: user.Username, UID: user.UID, Groups: user.Groups,
		NonResourceAttributes: &authz.NonResourceAttributes{Verb: "post", Path: "/olares/integration" + path},
	}}, metav1.CreateOptions{})
	if err != nil || access == nil || access.Status.EvaluationError != "" {
		return http.StatusServiceUnavailable
	}
	if !access.Status.Allowed || access.Status.Denied {
		return http.StatusForbidden
	}
	return http.StatusOK
}

func registerNative(h *server.Hertz, r *reviewer) {
	customizedRegister(h)
	group := h.Group("/native", func(ctx context.Context, c *app.RequestContext) {
		reviewCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		status := r.authorize(reviewCtx, string(c.Path()), string(c.GetHeader("l5d-client-id")), string(c.GetHeader("Authorization")))
		cancel()
		if status != http.StatusOK {
			c.AbortWithStatus(status)
			return
		}
		c.Next(ctx)
	})
	group.POST("/api/account/list", account.GetList)
	group.POST("/api/account/retrieve", account.GetAccount)
	group.POST("/api/cookie/retrieve", cookie.GetCookie)
	group.POST("/tenant/:tenant/space-account", tenantSetting)
	group.POST("/tenant/:tenant/backup-password", tenantSetting)
}
