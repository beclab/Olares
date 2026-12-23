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

func TestV2OperationsRejectReusedStatusOpID(t *testing.T) {
	reusedID := uuid.NewString()

	tests := []struct {
		name   string
		invoke func(t *testing.T, headerID string) (statusCode int, specOp appv1alpha1.OpType, wantSpecOp appv1alpha1.OpType)
	}{
		{
			name: "upgrade",
			invoke: func(t *testing.T, headerID string) (int, appv1alpha1.OpType, appv1alpha1.OpType) {
				f := newUpgradeV2Fixture(t, appv1alpha1.Running)
				f.am.Status.OpID = reusedID
				f.am.Annotations[domain.AnnotationOperationRequestID] = reusedID
				origOp := f.am.Spec.OpType
				if err := f.handler.ctrlClient.Update(context.Background(), f.am); err != nil {
					t.Fatalf("seed AM: %v", err)
				}
				setOperationRequestID(f.req, headerID)
				f.handler.deliverUpgradeV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName, fullUpgradeOpts())
				return f.rec.Code, f.currentAM().Spec.OpType, origOp
			},
		},
		{
			name: "uninstall",
			invoke: func(t *testing.T, headerID string) (int, appv1alpha1.OpType, appv1alpha1.OpType) {
				f := newUninstallV2Fixture(t, appv1alpha1.Running)
				f.am.Status.OpID = reusedID
				f.am.Annotations[domain.AnnotationOperationRequestID] = reusedID
				origOp := f.am.Spec.OpType
				if err := f.handler.ctrlClient.Update(context.Background(), f.am); err != nil {
					t.Fatalf("seed AM: %v", err)
				}
				setOperationRequestID(f.req, headerID)
				f.handler.deliverUninstallV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName, defaultUninstallOpts())
				return f.rec.Code, f.currentAM().Spec.OpType, origOp
			},
		},
		{
			name: "cancel",
			invoke: func(t *testing.T, headerID string) (int, appv1alpha1.OpType, appv1alpha1.OpType) {
				f := newCancelV2Fixture(t, appv1alpha1.Installing)
				f.am.Status.OpID = reusedID
				if f.am.Annotations == nil {
					f.am.Annotations = make(map[string]string)
				}
				f.am.Annotations[domain.AnnotationOperationRequestID] = reusedID
				origOp := f.am.Spec.OpType
				if err := f.handler.ctrlClient.Update(context.Background(), f.am); err != nil {
					t.Fatalf("seed AM: %v", err)
				}
				setOperationRequestID(f.req, headerID)
				f.handler.deliverCancelV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName)
				return f.rec.Code, f.currentAM().Spec.OpType, origOp
			},
		},
		{
			name: "stop",
			invoke: func(t *testing.T, headerID string) (int, appv1alpha1.OpType, appv1alpha1.OpType) {
				f := newSuspendResumeV2Fixture(t, appv1alpha1.Running)
				f.am.Status.OpID = reusedID
				f.am.Annotations[domain.AnnotationOperationRequestID] = reusedID
				origOp := f.am.Spec.OpType
				if err := f.handler.ctrlClient.Update(context.Background(), f.am); err != nil {
					t.Fatalf("seed AM: %v", err)
				}
				setOperationRequestID(f.req, headerID)
				f.handler.deliverSuspendV2(context.Background(), f.req, f.resp,
					f.am, f.am.Spec.AppName, false)
				return f.rec.Code, f.currentAM().Spec.OpType, origOp
			},
		},
		{
			name: "resume",
			invoke: func(t *testing.T, headerID string) (int, appv1alpha1.OpType, appv1alpha1.OpType) {
				f := newSuspendResumeV2Fixture(t, appv1alpha1.Stopped)
				f.am.Status.OpID = reusedID
				f.am.Annotations[domain.AnnotationOperationRequestID] = reusedID
				origOp := f.am.Spec.OpType
				if err := f.handler.ctrlClient.Update(context.Background(), f.am); err != nil {
					t.Fatalf("seed AM: %v", err)
				}
				setOperationRequestID(f.req, headerID)
				err := f.handler.deliverResumeV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, f.am.Spec.AppName, false)
				if err == nil {
					t.Fatalf("deliverResumeV2 returned nil error, want conflict error")
				}
				if !strings.Contains(err.Error(), reusedID) {
					t.Fatalf("deliverResumeV2 error = %q, want it to mention %q", err.Error(), reusedID)
				}
				return f.rec.Code, f.currentAM().Spec.OpType, origOp
			},
		},
		{
			name: "apply-env",
			invoke: func(t *testing.T, headerID string) (int, appv1alpha1.OpType, appv1alpha1.OpType) {
				f := newApplyEnvV2Fixture(t, appv1alpha1.Running)
				f.am.Status.OpID = reusedID
				f.am.Annotations[domain.AnnotationOperationRequestID] = reusedID
				origOp := f.am.Spec.OpType
				if err := f.handler.ctrlClient.Update(context.Background(), f.am); err != nil {
					t.Fatalf("seed AM: %v", err)
				}
				setOperationRequestID(f.req, headerID)
				f.handler.deliverApplyEnvV2(context.Background(), f.req, f.resp,
					f.am.Name, f.am, "token")
				return f.rec.Code, f.currentAM().Spec.OpType, origOp
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name+"/canonical", func(t *testing.T) {
			code, gotOp, wantOp := tc.invoke(t, reusedID)
			if code != http.StatusConflict {
				t.Fatalf("status = %d, want 409 Conflict", code)
			}
			if gotOp != wantOp {
				t.Fatalf("Spec.OpType = %s, want unchanged %s", gotOp, wantOp)
			}
		})
		t.Run(tc.name+"/uppercase", func(t *testing.T) {
			code, gotOp, wantOp := tc.invoke(t, strings.ToUpper(reusedID))
			if code != http.StatusConflict {
				t.Fatalf("status = %d, want 409 Conflict", code)
			}
			if gotOp != wantOp {
				t.Fatalf("Spec.OpType = %s, want unchanged %s", gotOp, wantOp)
			}
		})
	}
}
