package v2alpha1

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"bytetrade.io/web3os/system-server/pkg/constants"
	"github.com/brancz/kube-rbac-proxy/pkg/authn"
	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/request/union"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

var _ authenticator.Request = (*tokenAuthenticator)(nil)

func (a *tokenAuthenticator) AuthenticateRequest(req *http.Request) (*authenticator.Response, bool, error) {
	cookie, err := req.Cookie(constants.AuthTokenCookieName)
	var token string
	if err != nil {
		if err != http.ErrNoCookie {
			return nil, false, fmt.Errorf("error retrieving cookie: %w", err)
		}
	}

	if err == nil && cookie != nil {
		token = cookie.Value
	}

	if token == "" {
		token = req.Header.Get(constants.AuthorizationTokenKey)
	}

	if token == "" {
		return nil, false, nil // No token found
	}

	claims, err := a.verify(req.Context(), token)
	if err != nil {
		return nil, false, err
	}
	return &authenticator.Response{
		User: &user.DefaultInfo{
			Name:   claims.Username,
			Groups: append([]string(nil), claims.Groups...),
			UID:    claims.Username,
		},
	}, true, nil
}

var _ authenticator.Request = (*autheliaNonceAuthenticator)(nil)

type autheliaNonceAuthenticator struct {
}

// AuthenticateRequest implements authenticator.Request.
func (a *autheliaNonceAuthenticator) AuthenticateRequest(req *http.Request) (*authenticator.Response, bool, error) {
	nonce := req.Header.Get(constants.AutheliaNonceKey)
	if nonce == "" {
		return nil, false, nil // No nonce found
	}

	if nonce != constants.Nonce {
		return nil, false, fmt.Errorf("invalid nonce")
	}

	// Backend requests or public requests with valid nonce are considered authenticated as the owner user.
	u := constants.Owner
	if u == "" {
		return nil, false, fmt.Errorf("owner is not set in environment variable")
	}

	klog.Info("authelia nonce verified successfully for user: ", u)
	response := authenticator.Response{
		User: &user.DefaultInfo{
			Name:   u,
			Groups: []string{"authelia:backend"},
			UID:    u,
		},
	}

	return &response, true, nil
}

func UnionAllAuthenticators(ctx context.Context, cfg *AuthnConfig, kubeClient kubernetes.Interface) (authenticator.Request, error) {
	var authenticator authenticator.Request

	// If OIDC configuration provided, use oidc authenticator
	if cfg.OIDC.IssuerURL != "" {
		oidcAuthenticator, err := authn.NewOIDCAuthenticator(ctx, cfg.OIDC)
		if err != nil {
			return nil, fmt.Errorf("failed to instantiate OIDC authenticator: %w", err)
		}

		go oidcAuthenticator.Run(ctx)
		authenticator = oidcAuthenticator
	} else {
		//Use Delegating authenticator
		klog.Infof("Valid token audiences: %s", strings.Join(cfg.Token.Audiences, ", "))

		tokenClient := kubeClient.AuthenticationV1()
		delegatingAuthenticator, err := authn.NewDelegatingAuthenticator(tokenClient, &cfg.AuthnConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to instantiate delegating authenticator: %w", err)
		}

		go delegatingAuthenticator.Run(ctx)
		authenticator = delegatingAuthenticator
	}

	// Only requests without an explicit user token may try other credentials.
	return union.NewFailOnError(
		newTokenAuthenticator(ctx, cfg.AutheliaURL),
		union.New(&autheliaNonceAuthenticator{}, authenticator),
	), nil
}
