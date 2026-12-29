package users

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type directoryRoundTripFunc func(*http.Request) (*http.Response, error)

func (f directoryRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDirectoryClientUserRequests(t *testing.T) {
	const userUUID = "cbca5394-5ae9-36f8-8d2d-86ba10327fe4"
	for _, tc := range []struct {
		name   string
		source string
		crdUID string
		status int
	}{
		{"ordinary create", DirectorySourceAppService, "", http.StatusCreated},
		{"bootstrap retry", DirectorySourceCRDSync, "kubernetes-user-uid", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := directoryRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodPost || req.URL.Path != "/api/users" || req.Header.Get("Authorization") != "Bearer service-token" {
					t.Fatal("unexpected Authelia create request")
				}
				var body map[string]string
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				want := map[string]string{
					"source": tc.source, "username": "alice", "olares_name": "alice@olares.cn", "email": "alice@example.com",
					"display_name": "Alice", "role": "normal", "creator": "owner-user", "password": "fixture-password",
				}
				if tc.crdUID != "" {
					want["crd_uid"] = tc.crdUID
				}
				if len(body) != len(want) {
					t.Fatal("unexpected fields in Authelia create request")
				}
				for key, value := range want {
					if body[key] != value {
						t.Errorf("wrong request field %s", key)
					}
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"username":"alice","display_name":"Alice","role":"normal","uuid":"` + userUUID + `"}`))}, nil
			})
			c := &DirectoryClient{baseURL: autheliaDirectoryURL, token: "service-token", http: &http.Client{Transport: transport}}
			got, err := c.Create(t.Context(), DirectoryCreateRequest{
				Source: tc.source, Username: "alice", OlaresName: "alice@olares.cn", Email: "alice@example.com", DisplayName: "Alice",
				Role: "normal", Creator: "owner-user", Password: "fixture-password", CRDUID: tc.crdUID,
			})
			if err != nil || got.UUID != userUUID {
				t.Fatalf("unexpected result: %v, error: %v", got, err)
			}
		})
	}

	for _, tc := range []struct {
		status  int
		wantErr bool
	}{
		{http.StatusNoContent, false},
		{http.StatusNotFound, false},
		{http.StatusConflict, true},
		{http.StatusServiceUnavailable, true},
	} {
		c := &DirectoryClient{baseURL: autheliaDirectoryURL, token: "service-token", http: &http.Client{Transport: directoryRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodDelete || req.URL.Path != "/api/users/alice" || req.URL.Query().Get("uuid") != userUUID || req.Body != nil {
				t.Fatal("unexpected Authelia delete request")
			}
			return &http.Response{StatusCode: tc.status, Body: http.NoBody}, nil
		})}}
		err := c.Delete(t.Context(), "alice", userUUID)
		if !tc.wantErr {
			if err != nil {
				t.Fatalf("HTTP %d: expected successful delete, got %v", tc.status, err)
			}
			continue
		}
		var statusErr *DirectoryStatusError
		if !errors.As(err, &statusErr) || statusErr.Status != tc.status {
			t.Fatalf("HTTP %d: unexpected delete error %v", tc.status, err)
		}
	}
}

func TestDirectoryClientGetUser(t *testing.T) {
	const userUUID = "70fdc7c7-b099-3a9f-a0ce-916a88690cee"
	for _, tc := range []struct {
		name     string
		status   int
		username string
		uuid     string
	}{
		{"found", http.StatusOK, "alice", userUUID},
		{"not found", http.StatusNotFound, "", ""},
		{"different user", http.StatusOK, "bob", userUUID},
		{"missing UUID", http.StatusOK, "alice", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &DirectoryClient{baseURL: autheliaDirectoryURL, token: "service-token", http: &http.Client{Transport: directoryRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.RequestURI() != "/api/users/alice" || req.Header.Get("Authorization") != "Bearer service-token" || req.Body != nil {
					t.Fatal("unexpected Authelia user lookup request")
				}
				body := `{"username":"` + tc.username + `","uuid":"` + tc.uuid + `","display_name":"Alice","email":"alice@example.com","role":"normal","creator":"owner-user"}`
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			user, err := c.Get(t.Context(), "alice")
			switch tc.name {
			case "found":
				if err != nil || user.UUID != userUUID || user.Role != "normal" {
					t.Fatalf("unexpected user lookup: %+v, %v", user, err)
				}
			case "not found":
				var status *DirectoryStatusError
				if !errors.As(err, &status) || status.Status != http.StatusNotFound {
					t.Fatalf("expected directory 404, got %v", err)
				}
			default:
				if err == nil {
					t.Fatal("invalid identity was accepted")
				}
			}
		})
	}
}

func TestDirectoryClientGetIdentity(t *testing.T) {
	const userUUID = "70fdc7c7-b099-3a9f-a0ce-916a88690cee"
	c := &DirectoryClient{baseURL: autheliaDirectoryURL, token: "service-token", http: &http.Client{Transport: directoryRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.RequestURI() != "/api/users/alice?view=directory" || req.Header.Get("Authorization") != "Bearer service-token" || req.Body != nil {
			t.Fatal("unexpected directory identity request")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"username":"alice","uuid":"` + userUUID + `"}`))}, nil
	})}}
	user, err := c.GetIdentity(t.Context(), "alice")
	if err != nil || user.UUID != userUUID {
		t.Fatalf("unexpected directory identity: %+v, %v", user, err)
	}
}
