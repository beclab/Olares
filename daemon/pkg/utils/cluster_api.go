package utils

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"k8s.io/klog/v2"
)

const (
	clusterDNS        = "10.233.0.3"
	autheliaVerifyURL = "http://authelia-backend.os-framework.svc.cluster.local:9091/auth/token/verify"

	Owner  string = "owner"
	Admin  string = "admin"
	Normal string = "normal"
)

type ValidToken struct {
	Username string
	Groups   []string
}

func GetClusterHttpClient() *http.Client {
	clusterResolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return net.Dial("udp", clusterDNS+":53")
		},
	}

	transport := &http.Transport{
		DialContext: (&net.Dialer{Resolver: clusterResolver}).DialContext,
	}
	client := &http.Client{Transport: transport}
	return client
}

func AccessTokenValidate(token string) (valid bool, tokenData *ValidToken, err error) {
	if len(token) == 0 {
		klog.Error("no token provided for verification")
		return false, nil, errors.New("no token provided for verification")
	}

	username, err := verifyAccessToken(tokenVerifyClient, token)
	if err != nil {
		return false, nil, err
	}

	// get user groups from cluster
	client, err := GetDynamicClient()
	if err != nil {
		klog.Errorf("failed to get dynamic client: %v", err)
		return false, nil, err
	}
	role, err := GetUserRole(context.Background(), username, client)
	if err != nil {
		klog.Errorf("failed to get user role: %v", err)
		return false, nil, err
	}

	return true, &ValidToken{
		Username: username,
		Groups:   []string{role},
	}, nil
}

var tokenVerifyClient = func() *http.Client {
	client := GetClusterHttpClient()
	client.Timeout = 10 * time.Second
	// Never send the token to a redirect target.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}()

func verifyAccessToken(client *http.Client, token string) (string, error) {
	body, err := json.Marshal(map[string]string{"access_token": token})
	if err != nil {
		return "", err
	}
	resp, err := client.Post(autheliaVerifyURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", errors.New("Authelia token verification unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Authelia token verification returned HTTP %d", resp.StatusCode)
	}

	// Use only the verified identity. Authorization still uses the live User CRD.
	const maxResponse = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	var verified struct {
		Username string `json:"username"`
		Status   string `json:"status"`
	}
	if err != nil || len(data) > maxResponse || json.Unmarshal(data, &verified) != nil ||
		verified.Status == "invalid token" || strings.TrimSpace(verified.Username) == "" {
		return "", errors.New("invalid Authelia token verification response")
	}
	return verified.Username, nil
}

func (t *ValidToken) IsAdmin() bool {
	for _, group := range t.Groups {
		switch group {
		case Admin, Owner:
			return true
		}
	}
	return false
}

func (t *ValidToken) IsOwner() bool {
	for _, group := range t.Groups {
		if group == Owner {
			return true
		}
	}
	return false
}
