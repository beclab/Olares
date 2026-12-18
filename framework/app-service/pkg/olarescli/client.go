package olarescli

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

	"k8s.io/client-go/rest"
)

const credentialPath = "/api/app-credentials"

type Grant struct {
	SID          string `json:"sid"`
	Username     string `json:"username"`
	ClientID     string `json:"client_id"`
	ExpiresAt    string `json:"expires_at"`
	RefreshToken string `json:"refresh_token"`
	OlaresID     string `json:"-"`
	AppName      string `json:"-"`
}

type credentialRequest struct {
	Username       string `json:"username"`
	AppName        string `json:"app_name"`
	InstallationID string `json:"installation_id"`
	RefreshToken   string `json:"refresh_token,omitempty"`
	PreviousSID    string `json:"previous_sid,omitempty"`
}

func (r credentialRequest) clientID() string {
	return "app:" + r.AppName + ":" + r.Username + ":" + r.InstallationID
}

type credentialAPIError struct {
	Status int
}

func (e *credentialAPIError) Error() string {
	return fmt.Sprintf("Authelia application credential API returned HTTP %d", e.Status)
}

type Client struct {
	baseURL   string
	token     string
	tokenFile string
	http      *http.Client
}

func NewClient(config *rest.Config) *Client {
	return &Client{
		baseURL:   "http://authelia-backend.os-framework.svc.cluster.local:9091",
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

func (c *Client) submit(ctx context.Context, input credentialRequest) (*Grant, error) {
	var grant Grant
	wantStatus := http.StatusCreated
	claiming := input.RefreshToken != ""
	if claiming {
		wantStatus = http.StatusOK
	}
	if err := c.do(ctx, http.MethodPost, credentialPath, input, wantStatus, &grant); err != nil {
		return nil, err
	}
	if grant.Username != input.Username || grant.ClientID != input.clientID() ||
		grant.SID == "" || (grant.RefreshToken == "") != claiming {
		return nil, fmt.Errorf("unexpected Authelia application credential identity or response")
	}
	return &grant, nil
}

func (c *Client) list(ctx context.Context, username string) ([]Grant, error) {
	var result struct {
		Credentials []Grant `json:"credentials"`
	}
	path := credentialPath + "?" + url.Values{"username": {username}}.Encode()
	if err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &result); err != nil {
		return nil, err
	}
	if result.Credentials == nil {
		return nil, fmt.Errorf("Authelia response is missing the application credential list")
	}
	seen := make(map[string]bool, len(result.Credentials))
	for _, grant := range result.Credentials {
		if grant.Username != username || grant.SID == "" || seen[grant.SID] || grant.RefreshToken != "" {
			return nil, fmt.Errorf("unexpected entry in the Authelia application credential list")
		}
		seen[grant.SID] = true
	}
	return result.Credentials, nil
}

func (c *Client) revoke(ctx context.Context, username, sid string) error {
	path := credentialPath + "/" + url.PathEscape(sid) + "?" + url.Values{"username": {username}}.Encode()
	return c.do(ctx, http.MethodDelete, path, nil, http.StatusNoContent, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body any, wantStatus int, result any) error {
	var input io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, input)
	if err != nil {
		return err
	}
	token := c.token
	if c.tokenFile != "" {
		raw, err := os.ReadFile(c.tokenFile)
		if err != nil {
			return fmt.Errorf("read app-service service account token: %w", err)
		}
		token = strings.TrimSpace(string(raw))
	}
	if token == "" {
		return fmt.Errorf("Authelia application credential API requires the app-service service account token")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		return &credentialAPIError{Status: resp.StatusCode}
	}
	if result != nil {
		if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
			return fmt.Errorf("invalid Authelia application credential response")
		}
	}
	return nil
}
