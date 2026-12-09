package v1alpha1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bytetrade.io/web3os/bfl/internal/log"
	"bytetrade.io/web3os/bfl/pkg/api/response"
	"bytetrade.io/web3os/bfl/pkg/constants"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/emicklei/go-restful/v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestResetPasswordRequiresAcceptanceFromTheAuthReceiver(t *testing.T) {
	log.InitLog(log.LevelError)
	for _, tc := range []struct {
		name   string
		status int
	}{{"denied", http.StatusForbidden}, {"redirect", http.StatusTemporaryRedirect}, {"accepted", http.StatusOK}} {
		t.Run(tc.name, func(t *testing.T) {
			user := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{constants.UserTerminusWizardStatus: string(constants.WaitResetPassword)}}}
			if tc.status == http.StatusOK {
				// Completed users may change their password without starting Wizard cleanup.
				user.Annotations[constants.UserTerminusWizardStatus] = string(constants.Completed)
			}
			initial := user.Annotations[constants.UserTerminusWizardStatus]
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user).Build()
			h := New(c)
			if h.auth.GetClient().Jar != nil {
				t.Fatal("password reset client must not share cookies between users")
			}
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/api/reset/alice/password" ||
					r.Header.Get(constants.UserAuthorizationTokenKey) != "test-session" || r.Header.Get(constants.HeaderBflUserKey) != "alice" {
					t.Error("request did not use the enrolled identity and password receiver")
				}
				if r.URL.Path == "/other" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				w.Header().Set("Location", "/other")
				w.WriteHeader(tc.status)
			}))
			t.Cleanup(receiver.Close)
			h.auth.SetBaseURL(receiver.URL)
			api := restful.NewContainer()
			ws := new(restful.WebService).Path("/users").Consumes(restful.MIME_JSON).Produces(restful.MIME_JSON)
			ws.Route(ws.PUT("/{user}/password").To(h.handleResetUserPassword))
			api.Add(ws)
			req := httptest.NewRequest(http.MethodPut, "/users/alice/password", strings.NewReader(`{"current_password":"old","password":"new"}`))
			req.Header.Set("Content-Type", restful.MIME_JSON)
			req.Header.Set(constants.UserAuthorizationTokenKey, "test-session")
			out := httptest.NewRecorder()
			api.ServeHTTP(out, req)
			var result response.Header
			if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if out.Code != http.StatusOK || (result.Code == 0) != (tc.status == http.StatusOK) {
				t.Fatalf("receiver HTTP %d returned HTTP %d with API code %d", tc.status, out.Code, result.Code)
			}
			if err := c.Get(t.Context(), client.ObjectKey{Name: user.Name}, user); err != nil {
				t.Fatal(err)
			}
			if user.Annotations[constants.UserTerminusWizardStatus] != initial {
				t.Fatal("failed password reset advanced the Wizard")
			}
		})
	}
}
