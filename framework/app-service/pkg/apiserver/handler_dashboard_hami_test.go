package apiserver

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"os"
)

type desktopTestTransport func(*http.Request) (*http.Response, error)

func (f desktopTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDesktopHeadscaleBindsTheTokenAndLimitsPolicyWrites(t *testing.T) {
	fixtureToken := "header." + base64.RawURLEncoding.EncodeToString([]byte(`{"username":"alice"}`)) + ".signature"
	for _, test := range []struct {
		name, method, path, tenant string
		owner                      bool
		status                     int
	}{
		{"self mesh read", "GET", headscaleSelfMeshPath, "alice", false, 200},
		{"self mesh write", "PUT", headscaleSelfMeshPath, "alice", true, 200},
		{"different account", "GET", headscaleSelfMeshPath, "bob", true, 403},
		{"subaccount write", "PUT", headscaleSelfMeshPath, "alice", false, 403},
		{"bootstrap path", "GET", "/bootstrap/tailscale-authkey", "alice", true, 404},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/app-service/v1"+test.path, strings.NewReader(`{"enabled":false}`))
			request.Header.Set("X-Authorization", "Bearer "+fixtureToken)
			request.Header.Set("X-Bfl-User", "bob")
			response := httptest.NewRecorder()
			client := &http.Client{Transport: desktopTestTransport(func(req *http.Request) (*http.Response, error) {
				require.Equal(t, 200, test.status, "denied request must not reach the wrapper")
				require.Equal(t, "http://headscale-desktop.os-network:8002"+headscaleSelfMeshPath, req.URL.String())
				require.Equal(t, fixtureToken, req.Header.Get("X-Authorization"))
				require.Empty(t, req.Header.Get("X-Bfl-User"))
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"enabled":false}}`))}, nil
			})}
			serveDesktopHeadscale(response, request, test.tenant, "headscale-desktop.os-network:8002", client, func(context.Context) (bool, error) { return test.owner, nil })
			require.Equal(t, test.status, response.Code)
		})
	}
}

func TestDashboardHAMIUsesTheFixedBackendWithoutSessionHeaders(t *testing.T) {
	request := httptest.NewRequest("POST", hamiDashboardPrefix+"/api/vgpu/v1/gpus?node=a%2Bb", strings.NewReader(`{"filters":{}}`))
	request.Header.Set("Cookie", "auth_token=browser-token")
	request.Header.Set("X-Authorization", "browser-token")
	response := httptest.NewRecorder()
	client := &http.Client{Transport: desktopTestTransport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "http://hami-webui.kube-system:3000/api/vgpu/v1/gpus?node=a%2Bb", req.URL.String())
		require.Equal(t, "POST", req.Method)
		require.Empty(t, req.Header.Get("Cookie"))
		require.Empty(t, req.Header.Get("X-Authorization"))
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.JSONEq(t, `{"filters":{}}`, string(body))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[]}`))}, nil
	})}
	serveDashboardHAMI(response, request, "hami-webui.kube-system:3000", client, func(context.Context) (bool, error) { return true, nil })
	require.Equal(t, 200, response.Code)
	require.JSONEq(t, `{"data":[]}`, response.Body.String())
}

func TestDashboardHAMIDeniesUnapprovedOperationsBeforeDialing(t *testing.T) {
	for _, test := range []struct {
		method, path string
		admin        bool
		status       int
	}{
		{"POST", "/api/vgpu/v1/gpus", false, 403},
		{"DELETE", "/api/vgpu/v1/gpu", true, 404},
		{"GET", "/api/vgpu/v1/config", true, 404},
	} {
		t.Run(test.method+test.path, func(t *testing.T) {
			client := &http.Client{Transport: desktopTestTransport(func(*http.Request) (*http.Response, error) {
				t.Fatal("unauthorized request reached HAMI")
				return nil, nil
			})}
			response := httptest.NewRecorder()
			request := httptest.NewRequest(test.method, hamiDashboardPrefix+test.path, nil)
			serveDashboardHAMI(response, request, "hami-webui.kube-system:3000", client, func(context.Context) (bool, error) { return test.admin, nil })
			require.Equal(t, test.status, response.Code)
		})
	}
}

func TestHAMIDashboardReleaseMatchesFixedOperations(t *testing.T) {
	data, err := os.ReadFile("../../../../cli/pkg/systemaccess/desktop_operations.yaml")
	require.NoError(t, err)
	raw := string(data)
	dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(raw), 4096)
	var set, policy unstructured.Unstructured
	require.NoError(t, dec.Decode(&set))
	require.NoError(t, dec.Decode(&policy))
	matches, err := access.PolicyMatches(&set, &policy, nil)
	require.NoError(t, err)
	require.Len(t, matches, 31)
	require.Len(t, dashboardOperations, 7)
	for _, op := range dashboardOperations {
		require.Contains(t, matches, access.HTTPMatch{Method: op.Method, Path: op.Path})
	}
}

func TestDesktopOperationsRequireCanonicalIdentity(t *testing.T) {
	const url = "/app-service/v1/apps/notes/env"
	for _, test := range []struct {
		path, header string
		valid        bool
	}{{url, "", true}, {url + "?limit=5", "", true}, {url, "X-Bfl-User", false}, {url, "Authorization", false}, {url, "X-HTTP-Method-Override", false}, {url + "/..", "", false}, {url + "%2Fetc", "", false}, {url + ";admin", "", false}} {
		req := httptest.NewRequest("GET", test.path, nil)
		req.RemoteAddr = "127.0.0.1:4143"
		if test.header != "" {
			req.Header.Add(test.header, "untrusted")
		}
		require.Equal(t, test.valid, verifiedOperation(req, []string{"peer"}), test.path)
		require.False(t, verifiedOperation(req, []string{"peer", "peer"}))
		req.RemoteAddr = "192.0.2.3:4143"
		require.False(t, verifiedOperation(req, []string{"peer"}))
	}
}

func TestProvisioningRoleBoundary(t *testing.T) {
	for _, caller := range []string{"owner", "admin", "normal", ""} {
		for _, target := range []string{"owner", "admin", "normal", ""} {
			expected := map[string]bool{"owner/admin": true, "owner/normal": true, "admin/normal": true}
			require.Equal(t, expected[caller+"/"+target], canProvision(caller, target))
		}
	}
}
