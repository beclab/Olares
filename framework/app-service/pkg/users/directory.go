package users

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"k8s.io/client-go/rest"
)

const (
	DirectorySourceAppService = "app-service"
	DirectorySourceCRDSync    = "crd-sync"
	DirectoryUUIDAnnotation   = "bytetrade.io/lldap-user-uuid"
	autheliaDirectoryURL      = "http://authelia-backend.os-framework.svc.cluster.local:9091"
)

type DirectoryCreateRequest struct {
	Source      string `json:"source"`
	Username    string `json:"username"`
	OlaresName  string `json:"olares_name"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Creator     string `json:"creator"`
	Password    string `json:"password"`
	CRDUID      string `json:"crd_uid,omitempty"`
}

type DirectoryUser struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	UUID        string `json:"uuid"`
}

type DirectoryStatusError struct{ Status int }

func (e *DirectoryStatusError) Error() string {
	return fmt.Sprintf("Authelia user API returned HTTP %d", e.Status)
}

type DirectoryClient struct {
	baseURL   string
	http      *http.Client
	token     string
	tokenFile string
}

func NewDirectoryClient(config *rest.Config) *DirectoryClient {
	return &DirectoryClient{
		baseURL:   autheliaDirectoryURL,
		token:     config.BearerToken,
		tokenFile: config.BearerTokenFile,
		http: &http.Client{
			Transport: &http.Transport{},
			Timeout:   15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *DirectoryClient) do(req *http.Request) (*http.Response, error) {
	token := c.token
	if c.tokenFile != "" {
		data, err := os.ReadFile(c.tokenFile)
		if err != nil {
			return nil, fmt.Errorf("read app-service service account token: %w", err)
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" {
		return nil, fmt.Errorf("Authelia user API requires the app-service service account token")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return c.http.Do(req)
}

func (c *DirectoryClient) Create(ctx context.Context, user DirectoryCreateRequest) (DirectoryUser, error) {
	var created DirectoryUser
	body, err := json.Marshal(user)
	if err != nil {
		return created, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/users", bytes.NewReader(body))
	if err != nil {
		return created, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return created, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return created, &DirectoryStatusError{Status: resp.StatusCode}
	}
	created, err = readDirectoryUser(resp.Body, user.Username)
	if err != nil {
		return DirectoryUser{}, err
	}
	if created.Role != user.Role {
		return DirectoryUser{}, fmt.Errorf("unexpected identity in Authelia create-user response")
	}
	return created, nil
}

func (c *DirectoryClient) Get(ctx context.Context, username string) (DirectoryUser, error) {
	return c.get(ctx, username, "")
}

// GetIdentity reads the directory before the user's Kubernetes projection is available.
func (c *DirectoryClient) GetIdentity(ctx context.Context, username string) (DirectoryUser, error) {
	return c.get(ctx, username, "?view=directory")
}

func (c *DirectoryClient) get(ctx context.Context, username, query string) (DirectoryUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/users/"+url.PathEscape(username)+query, nil)
	if err != nil {
		return DirectoryUser{}, err
	}
	resp, err := c.do(req)
	if err != nil {
		return DirectoryUser{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return DirectoryUser{}, &DirectoryStatusError{Status: resp.StatusCode}
	}
	return readDirectoryUser(resp.Body, username)
}

func readDirectoryUser(body io.Reader, username string) (DirectoryUser, error) {
	var user DirectoryUser
	if err := json.NewDecoder(io.LimitReader(body, 8192)).Decode(&user); err != nil {
		return DirectoryUser{}, fmt.Errorf("invalid Authelia user response: %w", err)
	}
	if user.Username != username || !validDirectoryUUID(user.UUID) {
		return DirectoryUser{}, fmt.Errorf("unexpected identity in Authelia user response")
	}
	return user, nil
}

func (c *DirectoryClient) Delete(ctx context.Context, username, userUUID string) error {
	if !validDirectoryUUID(userUUID) {
		return fmt.Errorf("invalid LLDAP user UUID")
	}
	query := url.Values{"uuid": {userUUID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+"/api/users/"+url.PathEscape(username)+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return &DirectoryStatusError{Status: resp.StatusCode}
	}
	return nil
}

func validDirectoryUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}
