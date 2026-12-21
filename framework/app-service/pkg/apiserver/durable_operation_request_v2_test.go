package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	"github.com/emicklei/go-restful/v3"
)

func requireDurableRequestID(t *testing.T, annotations map[string]string) string {
	t.Helper()
	id := annotations[domain.AnnotationOperationRequestID]
	if id == "" {
		t.Fatalf("annotation %q is empty", domain.AnnotationOperationRequestID)
	}
	if _, err := uuid.Parse(id); err != nil {
		t.Fatalf("annotation %q = %q, want UUID: %v", domain.AnnotationOperationRequestID, id, err)
	}
	return id
}

func TestStampDurableOperationRequestInitializesNilAnnotations(t *testing.T) {
	annotations, requestID := stampDurableOperationRequest(nil, nil)
	if got := requireDurableRequestID(t, annotations); got != requestID {
		t.Fatalf("returned request ID = %q, stamped %q", requestID, got)
	}
}

func TestV2OperationsPersistDurableRequestID(t *testing.T) {
	tests := []struct {
		name   string
		invoke func(t *testing.T, callerID string) map[string]string
	}{
		{
			name: "install",
			invoke: func(t *testing.T, callerID string) map[string]string {
				f := newInstallV2Fixture(t)
				setOperationRequestID(f.req, callerID)
				f.handler.deliverInstallV2(context.Background(), f.req, f.resp,
					"nginx-alice-nginx", baseInstallAppCfg(), baseInstallReq(), baseInstallOpts())
				if f.rec.Code != http.StatusOK {
					t.Fatalf("status = %d, body=%s", f.rec.Code, f.rec.Body.String())
				}
				return f.currentAM("nginx-alice-nginx").Annotations
			},
		},
		{
			name: "upgrade",
			invoke: func(t *testing.T, callerID string) map[string]string {
				f := newUpgradeV2Fixture(t, appv1alpha1.Running)
				setOperationRequestID(f.req, callerID)
				f.handler.deliverUpgradeV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName, fullUpgradeOpts())
				return f.currentAM().Annotations
			},
		},
		{
			name: "uninstall",
			invoke: func(t *testing.T, callerID string) map[string]string {
				f := newUninstallV2Fixture(t, appv1alpha1.Running)
				setOperationRequestID(f.req, callerID)
				f.handler.deliverUninstallV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName, defaultUninstallOpts())
				return f.currentAM().Annotations
			},
		},
		{
			name: "cancel",
			invoke: func(t *testing.T, callerID string) map[string]string {
				f := newCancelV2Fixture(t, appv1alpha1.Installing)
				setOperationRequestID(f.req, callerID)
				f.handler.deliverCancelV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName)
				return f.currentAM().Annotations
			},
		},
		{
			name: "stop",
			invoke: func(t *testing.T, callerID string) map[string]string {
				f := newSuspendResumeV2Fixture(t, appv1alpha1.Running)
				setOperationRequestID(f.req, callerID)
				f.handler.deliverSuspendV2(context.Background(), f.req, f.resp,
					f.am, f.am.Spec.AppName, false)
				return f.currentAM().Annotations
			},
		},
		{
			name: "resume",
			invoke: func(t *testing.T, callerID string) map[string]string {
				f := newSuspendResumeV2Fixture(t, appv1alpha1.Stopped)
				setOperationRequestID(f.req, callerID)
				if err := f.handler.deliverResumeV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName, false); err != nil {
					t.Fatalf("deliverResumeV2: %v", err)
				}
				return f.currentAM().Annotations
			},
		},
		{
			name: "apply-env",
			invoke: func(t *testing.T, callerID string) map[string]string {
				f := newApplyEnvV2Fixture(t, appv1alpha1.Running)
				setOperationRequestID(f.req, callerID)
				f.handler.deliverApplyEnvV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, "token")
				return f.currentAM().Annotations
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name+"/minted", func(t *testing.T) {
			requireDurableRequestID(t, tc.invoke(t, ""))
		})
		t.Run(tc.name+"/caller-chosen", func(t *testing.T) {
			want := uuid.NewString()
			if got := requireDurableRequestID(t, tc.invoke(t, strings.ToUpper(want))); got != want {
				t.Fatalf("request id = %q, want the caller's %q in canonical form", got, want)
			}
		})
		t.Run(tc.name+"/not-a-uuid", func(t *testing.T) {
			if got := requireDurableRequestID(t, tc.invoke(t, "op-1")); got == "op-1" {
				t.Fatalf("request id = %q: a value that is not a UUID must not be stamped", got)
			}
		})
	}
}

// setOperationRequestID sets the X-Operation-Request-Id header, or leaves the
// request without one when id is empty.
func setOperationRequestID(req *restful.Request, id string) {
	if id != "" {
		req.Request.Header.Set(constants.OperationRequestIDHeader, id)
	}
}

func TestInstallV2AnswersWithTheCallerRequestID(t *testing.T) {
	f := newInstallV2Fixture(t)
	want := uuid.NewString()
	setOperationRequestID(f.req, want)
	f.handler.deliverInstallV2(context.Background(), f.req, f.resp,
		"nginx-alice-nginx", baseInstallAppCfg(), baseInstallReq(), baseInstallOpts())
	if f.rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", f.rec.Code, f.rec.Body.String())
	}
	if !strings.Contains(f.rec.Body.String(), want) {
		t.Fatalf("response does not carry the caller's request id %q as opID: %s", want, f.rec.Body.String())
	}
}

func TestStampDurableOperationRequestWithoutRequestMintsID(t *testing.T) {
	_, first := stampDurableOperationRequest(nil, nil)
	_, second := stampDurableOperationRequest(nil, nil)
	if first == second {
		t.Fatalf("two stamps without a request share id %q", first)
	}
}

func TestV2OperationInvocationMintsFreshRequestID(t *testing.T) {
	const name = "nginx-alice-nginx"
	f := newInstallV2Fixture(t)
	invoke := func() string {
		rec := httptest.NewRecorder()
		req := restful.NewRequest(httptest.NewRequest(http.MethodPost, "/apps/nginx/install", nil))
		resp := restful.NewResponse(rec)
		resp.SetRequestAccepts(restful.MIME_JSON)

		f.handler.deliverInstallV2(context.Background(), req, resp,
			name, baseInstallAppCfg(), baseInstallReq(), baseInstallOpts())
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		return requireDurableRequestID(t, f.currentAM(name).Annotations)
	}

	first := invoke()
	rec := httptest.NewRecorder()
	req := restful.NewRequest(httptest.NewRequest(http.MethodPost, "/apps/nginx/install", nil))
	resp := restful.NewResponse(rec)
	resp.SetRequestAccepts(restful.MIME_JSON)
	f.handler.deliverInstallV2(context.Background(), req, resp,
		name, baseInstallAppCfg(), baseInstallReq(), baseInstallOpts())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("second install status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	if got := requireDurableRequestID(t, f.currentAM(name).Annotations); got != first {
		t.Fatalf("request id = %q, want the first id %q", got, first)
	}
}

func TestSuspendV2_MalformedConfigPreservesLastOperation(t *testing.T) {
	f := newSuspendResumeV2Fixture(t, appv1alpha1.Running)
	f.am.Annotations[domain.AnnotationOperationRequestID] = "seed-op-id"
	f.am.Spec.Config = "{not json"
	if err := f.handler.ctrlClient.Update(context.Background(), f.am); err != nil {
		t.Fatalf("seed prior request and malformed config: %v", err)
	}

	rec := httptest.NewRecorder()
	req := restful.NewRequest(httptest.NewRequest(http.MethodPost, "/apps/nginx/suspend", nil))
	resp := restful.NewResponse(rec)
	resp.SetRequestAccepts(restful.MIME_JSON)
	f.handler.deliverSuspendV2(context.Background(), req, resp,
		f.am, f.am.Spec.AppName, false)

	updated := f.currentAM()
	if got := updated.Annotations[domain.AnnotationOperationRequestID]; got != "seed-op-id" || updated.Spec.OpType != appv1alpha1.InstallOp {
		t.Fatalf("malformed stop changed the last operation: op=%s id=%q", updated.Spec.OpType, got)
	}
}
