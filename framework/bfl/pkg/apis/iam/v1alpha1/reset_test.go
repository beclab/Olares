package v1alpha1

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bytetrade.io/web3os/bfl/internal/log"
	"bytetrade.io/web3os/bfl/pkg/constants"
	"bytetrade.io/web3os/bfl/pkg/utils/wizard"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/emicklei/go-restful/v3"
	apps "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type resetTransport func(*http.Request) (*http.Response, error)

func (r resetTransport) RoundTrip(req *http.Request) (*http.Response, error) { return r(req) }

func requireResetValue[T comparable](t *testing.T, expected, actual T) {
	t.Helper()
	if expected != actual {
		t.Fatal("unexpected reset value")
	}
}

func TestResetPasswordBoundary(t *testing.T) {
	log.InitLog(log.LevelError)
	oldName, oldNS := constants.Username, constants.Namespace
	constants.Username, constants.Namespace = "alice", "user-space-alice"
	t.Cleanup(func() { constants.Username, constants.Namespace = oldName, oldNS })
	for _, tt := range []struct {
		name, target, mesh string
		tokens             []string
		status, calls      int
	}{
		{"wrong tenant", "bob", "os-mesh", []string{"test"}, 200, 0},
		{"no mesh", "alice", "", []string{"test"}, 200, 0},
		{"malformed", "alice", "os-mesh", []string{"test"}, 200, 0},
		{"unchanged", "alice", "os-mesh", []string{"test"}, 200, 0},
		{"missing", "alice", "os-mesh", nil, 200, 0},
		{"duplicates", "alice", "os-mesh", []string{"test", "ambiguous"}, 200, 0},
		{"redirect", "alice", "os-mesh", []string{"test"}, 307, 1},
		{"denied", "alice", "os-mesh", []string{"test"}, 403, 1},
		{"replaced", "alice", "os-mesh", []string{"test"}, 200, 1},
		{"cleanup conflict", "alice", "os-mesh", []string{"test"}, 200, 1},
		{"foreign release", "alice", "os-mesh", []string{"test"}, 200, 1},
		{"accepted", "alice", "os-mesh", []string{"test"}, 200, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OLARES_MESH_NAMESPACE", tt.mesh)
			u := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "user"}}
			w := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "wizard", Namespace: "user-space-alice", UID: "wizard", Labels: map[string]string{"app": "wizard"}, Annotations: map[string]string{"meta.helm.sh/release-namespace": "user-space-alice", "meta.helm.sh/release-name": "wizard-alice"}}}
			w.Spec.Template.Spec.ServiceAccountName = "bfl-wizard"
			if tt.name == "foreign release" {
				w.Annotations["meta.helm.sh/release-name"] = "wizard-bob"
			}
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(u, w).Build()
			h := New(c)
			if tt.name == "cleanup conflict" {
				h.ctrlClient = failWizardDelete{c}
			}
			if h.auth.Transport.(*http.Transport).Proxy != nil {
				t.Fatal("proxy enabled")
			}
			calls := 0
			h.auth.Transport = resetTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if tt.name == "replaced" {
					if err := c.Delete(t.Context(), u); err != nil {
						t.Fatal(err)
					}
					u.UID = "replacement"
					u.ResourceVersion = ""
					if err := c.Create(t.Context(), u); err != nil {
						t.Fatal(err)
					}
				}
				requireResetValue(t, "POST", r.Method)
				requireResetValue(t, "http://authelia-backend.os-framework:9091/api/reset/alice/password", r.URL.String())
				requireResetValue(t, "test", r.Header.Get("X-Authorization"))
				requireResetValue(t, "alice", r.Header.Get("X-BFL-USER"))
				requireResetValue(t, "authelia-backend.os-framework.serviceaccount.identity.os-mesh.cluster.local", r.Header.Get("l5d-require-id"))
				requireResetValue(t, "", r.Header.Get("Cookie"))
				requireResetValue(t, "", r.Header.Get("Authorization"))
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				requireResetValue(t, `{"current_password":"old","password":"new"}`, string(b))
				return &http.Response{StatusCode: tt.status, Header: http.Header{"Location": {"http://elsewhere.invalid/"}}, Body: io.NopCloser(strings.NewReader("private-upstream-body"))}, nil
			})
			ws := new(restful.WebService)
			ws.Path("/users").Consumes(restful.MIME_JSON).Produces(restful.MIME_JSON)
			ws.Route(ws.PUT("/{user}/password").To(h.handleResetUserPassword))
			router := restful.NewContainer()
			router.Add(ws)
			body := `{"current_password":"old","password":"new"}`
			if tt.name == "malformed" {
				body = "{"
			}
			if tt.name == "unchanged" {
				body = `{"current_password":"old","password":"old"}`
			}
			req := httptest.NewRequest(http.MethodPut, "/users/"+tt.target+"/password", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Cookie", "ignore")
			req.Header.Set("Authorization", "ignore")
			for _, v := range tt.tokens {
				req.Header.Add("X-Authorization", v)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			requireResetValue(t, tt.calls, calls)
			if strings.Contains(rec.Body.String(), "private-upstream-body") {
				t.Fatal("upstream body leaked")
			}
			if err := c.Get(t.Context(), client.ObjectKeyFromObject(u), u); err != nil {
				t.Fatal(err)
			}
			err := c.Get(t.Context(), client.ObjectKeyFromObject(w), w)
			if tt.name == "cleanup conflict" || tt.name == "foreign release" {
				requireResetValue(t, string(constants.Completed), u.Annotations[constants.UserTerminusWizardStatus])
				if err != nil || rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "failed") {
					t.Fatalf("accepted password must not be retried, response %d: %s", rec.Code, rec.Body.String())
				}
				if err := wizard.Cleanup(t.Context(), c, "stale"); err != nil && tt.name == "cleanup conflict" {
					t.Fatal(err)
				}
				if err := c.Get(t.Context(), client.ObjectKeyFromObject(w), w); err != nil {
					t.Fatal("stale user removed wizard")
				}
				if tt.name == "cleanup conflict" {
					for i := 0; i < 2; i++ {
						if err := wizard.Cleanup(t.Context(), c, u.UID); err != nil {
							t.Fatal(err)
						}
					}
					if !apierrors.IsNotFound(c.Get(t.Context(), client.ObjectKeyFromObject(w), w)) || calls != 1 {
						t.Fatal("cleanup did not converge independently")
					}
				}
			} else if tt.name == "accepted" {
				requireResetValue(t, string(constants.Completed), u.Annotations[constants.UserTerminusWizardStatus])
				if !apierrors.IsNotFound(err) {
					t.Fatal("wizard was not deleted")
				}
			} else {
				requireResetValue(t, "", u.Annotations[constants.UserTerminusWizardStatus])
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

type failWizardDelete struct{ client.Client }

func (c failWizardDelete) Delete(context.Context, client.Object, ...client.DeleteOption) error {
	return errors.New("unavailable")
}
