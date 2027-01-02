// Package spaceaccount reads the Olares Space account a user has bound.
package spaceaccount

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/pkg/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Account is what BFL needs to act on Olares Space.
type Account struct {
	AccessToken string
	UserID      string
}

const (
	tokenPath         = "/var/run/secrets/olares-integration/token"
	credentialService = "http://integration-api.os-protected:8090"
)

var httpClient = resty.NewWithClient(&http.Client{Transport: &http.Transport{IdleConnTimeout: 90 * time.Second}, Timeout: 30 * time.Second}).SetRedirectPolicy(resty.NoRedirectPolicy())

// Get returns the owner's Olares Space account. It acts as
// this BFL, which can only reach its own user.
func Get(ctx context.Context, ownerUsername, terminusName string) (*Account, error) {
	return get(ctx, credentialService, ownerUsername, terminusName, tokenPath, httpClient)
}

func get(ctx context.Context, service, owner, name, tokenFile string, client *resty.Client) (*Account, error) {
	if len(validation.IsDNS1123Label(owner)) != 0 || len(owner) > 51 || name == "" {
		return nil, errors.New("invalid owner or space account")
	}
	// Read for every request, because the kubelet rotates it.
	raw, err := os.ReadFile(tokenFile)
	token := string(raw)
	if err != nil || token == "" || strings.ContainsAny(token, " \t\r\n,") {
		return nil, errors.New("integration credential unavailable")
	}
	endpoint := service + "/api/v2/users/" + owner + "/credentials"
	request := func(method, path string, out any) error {
		var failure struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		r, err := client.R().SetContext(ctx).SetHeader("l5d-require-id", "integration.os-protected.serviceaccount.identity.os-mesh.cluster.local").
			SetAuthToken(token).SetResult(out).SetError(&failure).Execute(method, endpoint+path)
		if err != nil {
			return errors.New("space account service unavailable")
		}
		if r.StatusCode() == http.StatusOK {
			return nil
		}
		switch failure.Error.Code {
		case "grant_revoked":
			return errors.New("access to the Olares Space account is turned off for external network in Settings > Integration")
		case "needs_reauth":
			return errors.New("the Olares Space account has expired, sign in to it again")
		}
		return fmt.Errorf("space account lookup failed (HTTP %d)", r.StatusCode())
	}
	var list struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := request(http.MethodGet, "?provider=space", &list); err != nil {
		return nil, err
	}
	for _, item := range list.Items {
		if item.Name != name {
			continue
		}
		var account struct {
			Config struct {
				UserID string `json:"user_id"`
			} `json:"config"`
			Material struct {
				AccessToken string `json:"access_token"`
			} `json:"material"`
		}
		if err := request(http.MethodPost, "/"+url.PathEscape(item.ID)+"/reveal", &account); err != nil {
			return nil, err
		}
		if account.Material.AccessToken == "" || account.Config.UserID == "" {
			return nil, errors.New("the Olares Space account is incomplete")
		}
		return &Account{AccessToken: account.Material.AccessToken, UserID: account.Config.UserID}, nil
	}
	return nil, errors.New("no Olares Space account is bound")
}
