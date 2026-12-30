package users

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"bytetrade.io/web3os/tapr/pkg/kubesphere"
)

const vaultBaseURL = "http://infisical-service.os-protected:8080/user/"

// A registry cannot select the destination of the dedicated vault token.
func vaultCallback(ctx context.Context, target, action string, user *kubesphere.User) error {
	if (action != "create" && action != "delete") || target != vaultBaseURL+action || user.UID == "" || user.Spec.Email == "" {
		return errors.New("invalid vault callback")
	}
	return sendVaultEvent(ctx, target, user, os.ReadFile, vaultHTTP)
}

func sendVaultEvent(ctx context.Context, target string, user *kubesphere.User, read func(string) ([]byte, error), client *http.Client) error {
	token, err := read("/var/run/olares/vault/token")
	if err != nil || len(bytes.TrimSpace(token)) == 0 {
		return errors.New("vault identity unavailable")
	}
	data, err := json.Marshal(map[string]string{"uid": string(user.UID), "name": user.Name, "email": user.Spec.Email})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("l5d-require-id", "infisical-sa.os-protected.serviceaccount.identity.os-mesh.cluster.local")
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("vault callback unavailable")
	}
	defer resp.Body.Close()
	return checkVaultAck(resp)
}

var vaultHTTP = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func checkVaultAck(resp *http.Response) error {
	var ack struct {
		Code *int `json:"code"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vault callback returned HTTP %d", resp.StatusCode)
	}
	if err != nil || len(body) > 4096 || json.Unmarshal(body, &ack) != nil || ack.Code == nil {
		return errors.New("invalid vault callback acknowledgement")
	}
	if *ack.Code != 0 {
		return fmt.Errorf("vault callback rejected event with code %d", *ack.Code)
	}
	return nil
}
