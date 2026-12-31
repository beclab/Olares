package apiserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/client/clientset"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/pkg/generated/clientset/versioned"
	"github.com/emicklei/go-restful/v3"
	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/rest/fake"
)

// Apply the handler's actual merge patch to a single installation in memory.
func authLevelRequest(t *testing.T, a *app.Application) func(string, string, string) int {
	t.Helper()
	const path = "/apis/app.bytetrade.io/v1alpha1/applications"
	transport := fake.CreateHTTPClient(func(r *http.Request) (*http.Response, error) {
		resp := httptest.NewRecorder()
		resp.Header().Set("Content-Type", restful.MIME_JSON)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == path:
			require.NoError(t, json.NewEncoder(resp).Encode(app.ApplicationList{Items: []app.Application{*a}}))
			return resp.Result(), nil
		case r.Method == http.MethodGet && r.URL.Path == path+"/"+a.Name:
		case r.Method == http.MethodPatch && r.URL.Path == path+"/"+a.Name:
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			before, err := json.Marshal(a)
			require.NoError(t, err)
			after, err := jsonpatch.MergePatch(before, raw)
			require.NoError(t, err)
			var next app.Application
			require.NoError(t, json.Unmarshal(after, &next))
			*a = next
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		require.NoError(t, json.NewEncoder(resp).Encode(a))
		return resp.Result(), nil
	})
	c, err := versioned.NewForConfigAndClient(&rest.Config{Host: "https://test.invalid", QPS: -1}, transport)
	require.NoError(t, err)
	return func(caller, entrance, level string) int {
		body := `{"authorizationLevel":{"authorization_level":"` + level + `"}}`
		req := restful.NewRequest(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		req.PathParameters()[ParamAppName], req.PathParameters()[ParamEntranceName] = a.Spec.Name, entrance
		req.SetAttribute(constants.UserContextAttribute, caller)
		req.SetAttribute(constants.KubeSphereClientAttribute, &clientset.ClientSet{AppClient: c})
		resp := httptest.NewRecorder()
		new(Handler).setupAppAuthLevel(req, restful.NewResponse(resp))
		return resp.Code
	}
}

func TestSetupAppAuthLevelChanges(t *testing.T) {
	t.Setenv("TRAFFIC_ENTRY_UID", "installation")
	for _, tc := range []struct {
		name   string
		shared bool
		levels []string
	}{
		{"missing policy", false, []string{"internal", "private"}},
		{"return from public", false, []string{"public", "internal", "private"}},
		{"shared owner", true, []string{"public", "private", "internal", "private"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := dcApp("windows", "alice", "0f4137ed", tc.shared, "vnc-svc", "api")
			a.UID, a.ResourceVersion = "app", "1"
			a.Spec.Entrances[0].AuthLevel = "private"
			a.Spec.Settings = map[string]string{"policy": `{"api":{"default_policy":"two_factor"}}`}
			initial := a.DeepCopy()
			set := authLevelRequest(t, a)
			require.Equal(t, http.StatusBadRequest, set("alice", "vnc-svc", "unknown"))
			require.Equal(t, http.StatusBadRequest, set("alice", "missing", "public"))
			if tc.shared {
				require.Equal(t, http.StatusForbidden, set("bob", "vnc-svc", "public"))
			}
			require.Equal(t, initial, a)
			for _, level := range tc.levels {
				require.Equal(t, http.StatusOK, set("alice", "vnc-svc", level))
				require.Equal(t, initial.Spec.Entrances, a.Spec.Entrances)
				require.Equal(t, level, a.EffectiveEntrances("alice")[0].AuthLevel)
				var policy map[string]map[string]string
				require.NoError(t, json.Unmarshal([]byte(a.EffectiveSettings("alice")["policy"]), &policy))
				want := "system"
				if level == "public" {
					want = "public"
				}
				require.Equal(t, want, policy["vnc-svc"]["default_policy"], level)
				require.Equal(t, "two_factor", policy["api"]["default_policy"])
				if tc.shared {
					require.Equal(t, initial.Spec.Settings, a.Spec.Settings)
					require.Equal(t, "private", a.EffectiveEntrances("bob")[0].AuthLevel)
				}
			}
		})
	}
}

func TestSetupAppAuthLevelPreservesPolicy(t *testing.T) {
	t.Setenv("TRAFFIC_ENTRY_UID", "installation")
	a := dcApp("windows", "alice", "0f4137ed", false, "vnc-svc")
	const policy = `{"vnc-svc":{"default_policy":"two_factor","sub_policies":[{"uri":"/admin","policy":"deny"}]}}`
	a.Spec.Settings = map[string]string{"policy": policy}
	set := authLevelRequest(t, a)
	for _, level := range []string{"internal", "private"} {
		require.Equal(t, http.StatusOK, set("alice", "vnc-svc", level))
		require.JSONEq(t, policy, a.Spec.Settings["policy"])
	}
}

func TestSetupAppAuthLevelRestoresPrivate(t *testing.T) {
	t.Setenv("TRAFFIC_ENTRY_UID", "installation")
	a := dcApp("windows", "alice", "0f4137ed", false, "vnc-svc")
	set := authLevelRequest(t, a)
	for _, policy := range []string{
		"null", `{"vnc-svc":null}`, `{"vnc-svc":{"default_policy":""}}`,
		`{"vnc-svc":{"default_policy":"public"}}`, `{"vnc-svc":{"default_policy":"bypass"}}`,
	} {
		a.Spec.Settings = map[string]string{"authLevel": "null", "policy": policy}
		require.Equal(t, http.StatusOK, set("alice", "vnc-svc", "private"))
		require.Equal(t, "private", a.EffectiveEntrances("alice")[0].AuthLevel)
		require.JSONEq(t, `{"vnc-svc":{"default_policy":"system"}}`, a.Spec.Settings["policy"])
	}
	for _, key := range []string{"authLevel", "policy"} {
		a.Spec.Settings = map[string]string{key: "{"}
		before := a.DeepCopy()
		require.Equal(t, http.StatusInternalServerError, set("alice", "vnc-svc", "public"))
		require.Equal(t, before, a, "do not overwrite a corrupt policy or other entrances")
	}
}
