package app_service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"bytetrade.io/web3os/bfl/pkg/constants"
)

type listTransport func(*http.Request) (*http.Response, error)

func (f listTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTenantList(t *testing.T) {
	old := constants.Username
	constants.Username = "alice"
	t.Cleanup(func() { constants.Username = old })
	t.Setenv("TRAFFIC_BFL_LIST", "true")
	t.Setenv("OLARES_MESH_NAMESPACE", "os-mesh")
	t.Setenv(AppServiceHostEnv, "other.invalid")
	t.Setenv(AppServicePortEnv, "28080")
	for _, tc := range []struct {
		status int
		body   string
		valid  bool
	}{
		{200, "[]", true}, {200, "null", false}, {200, "[]{}", false}, {200, "invalid", false}, {307, "[]", false}, {403, "private", false},
	} {
		calls := 0
		c := Client{httpClient: &http.Client{Timeout: time.Second, Transport: listTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "GET" || r.URL.String() != "http://app-service.os-framework.svc.cluster.local:6755/app-service/v1/tenant/apps" || len(r.Header) != 1 || r.Header.Get("L5d-Require-Id") != "app-service-runtime.os-framework.serviceaccount.identity.os-mesh.cluster.local" {
				t.Fatal("unexpected list request")
			}
			return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"http://other.invalid"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}}
		if _, err := c.FetchUserAppList("bob"); err == nil {
			t.Fatal("accepted wrong tenant")
		}
		_, err := c.ListAppInfosByUser("alice")
		if (err == nil) != tc.valid || calls != 1 || err != nil && strings.Contains(err.Error(), "private") {
			t.Fatal("unexpected list result or redirect")
		}
	}
	t.Setenv("OLARES_MESH_NAMESPACE", "")
	if _, err := NewAppServiceClient().FetchUserAppList("alice"); err == nil {
		t.Fatal("accepted missing proxy")
	}
}
