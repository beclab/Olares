package hertz

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"integration/pkg/constant"
	"k8s.io/client-go/rest"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	authn "k8s.io/api/authentication/v1"
	authz "k8s.io/api/authorization/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	authnclient "k8s.io/client-go/kubernetes/typed/authentication/v1"
	authzclient "k8s.io/client-go/kubernetes/typed/authorization/v1"
)

type tokenStub struct {
	authnclient.TokenReviewInterface
	subject string
	valid   bool
	err     error
}

func (s tokenStub) Create(_ context.Context, req *authn.TokenReview, _ meta.CreateOptions) (*authn.TokenReview, error) {
	if req.Spec.Token != "fixture" {
		return nil, errors.New("unexpected token")
	}
	return &authn.TokenReview{Status: authn.TokenReviewStatus{Authenticated: s.valid, User: authn.UserInfo{Username: s.subject, UID: "uid"}}}, s.err
}

type accessStub struct {
	authzclient.SubjectAccessReviewInterface
	allowed bool
	err     error
	seen    *authz.SubjectAccessReview
}

func (s *accessStub) Create(_ context.Context, req *authz.SubjectAccessReview, _ meta.CreateOptions) (*authz.SubjectAccessReview, error) {
	s.seen = req
	return &authz.SubjectAccessReview{Status: authz.SubjectAccessReviewStatus{Allowed: s.allowed}}, s.err
}
func TestNativeAccess(t *testing.T) {
	const files = "files-server"
	const backup = "backup-cluster-view"
	const download = "download-cluster-view"
	const get = "/native/api/account/retrieve"
	const list = "/native/api/account/list"
	const cookie = "/native/api/cookie/retrieve"
	for _, tc := range []struct {
		name, path, peer, tokenSA, bearer string
		valid, granted                    bool
		reviewErr, accessErr              error
		status                            int
		reviewed                          bool
	}{
		{"files list", list, files, files, "Bearer fixture", true, true, nil, nil, 200, true},
		{"files retrieve", get, files, files, "Bearer fixture", true, true, nil, nil, 200, true},
		{"retired caller", list, "os-internal", "os-internal", "Bearer fixture", true, true, nil, nil, 403, false},
		{"retired bearer", get, files, "os-internal", "Bearer fixture", true, true, nil, nil, 403, false},
		{"search3", get, "search3", "search3", "Bearer fixture", true, true, nil, nil, 403, false},
		{"backup retrieve", get, backup, backup, "Bearer fixture", true, true, nil, nil, 200, true},
		{"download cookie", cookie, download, download, "Bearer fixture", true, true, nil, nil, 200, true},
		{"download account", get, download, download, "Bearer fixture", true, true, nil, nil, 403, false},
		{"files cookie", cookie, files, files, "Bearer fixture", true, true, nil, nil, 403, false},
		{"other identity", get, "unknown", files, "Bearer fixture", true, true, nil, nil, 403, false},
		{"wrong token owner", get, files, backup, "Bearer fixture", true, true, nil, nil, 403, false},
		{"expired token", get, files, files, "Bearer fixture", false, true, nil, nil, 403, false},
		{"missing bearer", get, files, files, "", true, true, nil, nil, 401, false},
		{"unknown path", "/native/api/account/create", files, files, "Bearer fixture", true, true, nil, nil, 403, false},
		{"revoked", get, files, files, "Bearer fixture", true, false, nil, nil, 403, true},
		{"token review unavailable", get, files, files, "Bearer fixture", true, true, errors.New("unavailable"), nil, 503, false},
		{"access review unavailable", get, files, files, "Bearer fixture", true, true, nil, errors.New("unavailable"), 503, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			subject := "system:serviceaccount:os-framework:" + tc.tokenSA
			access := &accessStub{allowed: tc.granted, err: tc.accessErr}
			r := reviewer{tokens: tokenStub{subject: subject, valid: tc.valid, err: tc.reviewErr}, access: access}
			got := r.authorize(context.Background(), tc.path, tc.peer+".os-framework.serviceaccount.identity.os-mesh.cluster.local", tc.bearer)
			if got != tc.status {
				t.Fatalf("got %s, want %d", http.StatusText(got), tc.status)
			}
			if (access.seen != nil) != tc.reviewed {
				t.Fatalf("unexpected access review: %v", access.seen)
			}
			if tc.reviewed {
				s := access.seen.Spec
				if s.User != subject || s.UID != "uid" || s.NonResourceAttributes.Path != "/olares/integration"+tc.path || s.NonResourceAttributes.Verb != "post" {
					t.Fatalf("wrong capability: %#v", s)
				}
			}
		})
	}
}

func TestNativeAccountHTTP(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/ListSecret" || r.Header.Get("X-Bfl-User") != "alice" || r.Header.Get("Authorization") != "" || r.URL.Query().Get("workspace") != "settings" {
			t.Error("unexpected Integration to vault request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":[{"name":"integration-account:google:drive","value":"{}"}]}`))
	}))
	defer upstream.Close()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	addr, port, workspace := constant.InfisicalAddr, constant.InfisicalPort, constant.Workspace
	defer func() { constant.InfisicalAddr, constant.InfisicalPort, constant.Workspace = addr, port, workspace }()
	constant.InfisicalAddr, constant.InfisicalPort, constant.Workspace = u.Scheme+"://"+u.Hostname(), u.Port(), "settings"
	h := server.New()
	access := &accessStub{allowed: true}
	registerNative(h, &reviewer{tokenStub{subject: "system:serviceaccount:os-framework:files-server", valid: true}, access})
	post := func(method, path, bearer string) *ut.ResponseRecorder {
		const payload = `{"user":"alice"}`
		return ut.PerformRequest(h.Engine, method, path, &ut.Body{Body: strings.NewReader(payload), Len: len(payload)},
			ut.Header{Key: "Content-Type", Value: "application/json"}, ut.Header{Key: "l5d-client-id", Value: "files-server.os-framework.serviceaccount.identity.os-mesh.cluster.local"}, ut.Header{Key: "Authorization", Value: bearer})
	}
	const path = "/native/api/account/list"
	response := post("POST", path, "Bearer fixture")
	var accounts struct{ Data []struct{ Name string } }
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &accounts) != nil || len(accounts.Data) != 1 || accounts.Data[0].Name != "drive" {
		t.Fatalf("native account list returned an unexpected response with status %d", response.Code)
	}
	access.allowed = false
	for _, tc := range []struct {
		method, path, token string
		status              int
	}{
		{"POST", path, "Bearer fixture", 403}, {"POST", path, "", 401}, {"GET", path, "Bearer fixture", 404},
		{"POST", "/native/api/cookie/retrieve", "Bearer fixture", 403},
		{"POST", "/api/account/list", "Bearer fixture", 404},
		{"POST", "/api/account/retrieve", "Bearer fixture", 404},
		{"POST", "/api/cookie/retrieve", "Bearer fixture", 404},
	} {
		if got := post(tc.method, tc.path, tc.token).Code; got != tc.status {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, got, tc.status)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("vault received %d requests", calls.Load())
	}
}

func TestReviewClientConfiguration(t *testing.T) {
	reviewer, err := newReviewer(&rest.Config{Host: "https://kubernetes.default.svc"})
	if err != nil || reviewer == nil || reviewer.tokens == nil || reviewer.access == nil {
		t.Fatal("missing Kubernetes reviewers", err)
	}
	if _, err := newReviewer(&rest.Config{Host: "://invalid"}); err == nil {
		t.Fatal("invalid Kubernetes host accepted")
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if _, err := inClusterReviewer(); err == nil {
		t.Fatal("missing in-cluster configuration accepted")
	}
}
