package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/compute/validation"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// suspendV2 records a stop request. The lifecycle worker releases accelerator
// allocations after the workloads using them have finished terminating.
func (h *Handler) suspendV2(req *restful.Request, resp *restful.Response) {
	app := req.PathParameter(ParamAppName)
	owner := req.Attribute(constants.UserContextAttribute).(string)

	request := &api.StopRequest{}
	if req.Request.ContentLength > 0 {
		if err := req.ReadEntity(request); err != nil {
			api.HandleBadRequest(resp, req, err)
			return
		}
	}
	if userspace.IsSysApp(app) {
		api.HandleBadRequest(resp, req, errors.New("sys app can not be suspend"))
		return
	}

	_, amPtr, ok := h.loadAuthorizedLifecycleAM(req.Request.Context(), req, resp, app, owner)
	if !ok {
		return
	}

	isAdmin, err := kubesphere.IsAdmin(req.Request.Context(), h.kubeConfig, owner)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	stopAll := isAdmin || request.All

	h.deliverSuspendV2(req.Request.Context(), req, resp, amPtr, app, stopAll)
}

func (h *Handler) deliverSuspendV2(
	ctx context.Context,
	req *restful.Request,
	resp *restful.Response,
	amPtr *v1alpha1.ApplicationManager,
	app string,
	stopAll bool,
) {
	am := *amPtr
	if blockIfRequestPending(resp, req, &am, v1alpha1.StopOp) {
		return
	}
	if !domain.DefaultTable.AllowsOp(am.Status.State, v1alpha1.StopOp) {
		api.HandleBadRequest(resp, req,
			fmt.Errorf("%s operation is not allowed for %s state", v1alpha1.StopOp, am.Status.State))
		return
	}

	var cfg appcfg.ApplicationConfig
	if err := appcfg.GetAppConfig(&am, &cfg); err != nil {
		api.HandleError(resp, req, err)
		return
	}

	patched := am.DeepCopy()
	patched.Spec.OpType = v1alpha1.StopOp
	if patched.Annotations == nil {
		patched.Annotations = make(map[string]string)
	}
	patched.Annotations[api.AppStopAllKey] = fmt.Sprintf("%t", stopAll)
	var opID string
	patched.Annotations, opID = stampDurableOperationRequest(patched.Annotations, req)
	if err := h.ctrlClient.Patch(ctx, patched, client.MergeFromWithOptions(&am, client.MergeFromWithOptimisticLock{})); err != nil {
		api.HandleError(resp, req, err)
		return
	}

	resp.WriteEntity(api.InstallationResponse{
		Response: api.Response{Code: 200},
		Data:     api.InstallationResponseData{UID: app, OpID: opID},
	})
}

// resumeV2 is the rewrite of `resume`.
//
// Design notes:
//
//   - Two pre-side-effects, not one:
//     1. validation.Run(ResumePressureValidators) — pure resource
//     gate; failure surfaces as a 400 with the standard
//     RequirementResp envelope.
//     2. compute.ApplyBindingSelection — MUTATING; may allocate
//     compute. If any subsequent step (spec patch, trigger)
//     fails, we MUST undo the allocation via
//     compute.DeleteAllocationsForApp to avoid orphaned
//     resources. Legacy handles this with `defer` +
//     `bindingAccepted bool`; we preserve that shape.
//
//   - Body carries a ComputeBinding selection the caller may
//     supply (empty -> stick with the install-time binding).
//
//   - One annotation: AppResumeAllKey. Legacy sets it to
//     "false" by default and only flips to "true" if
//     compute.ShouldIncludeSharedServerForResume returns true. We
//     mirror that in the outer shell.
//
// Not wired into the router yet.
func (h *Handler) resumeV2(req *restful.Request, resp *restful.Response) {
	app := req.PathParameter(ParamAppName)
	owner := req.Attribute(constants.UserContextAttribute).(string)

	request := &ResumeRequest{}
	if err := readOptionalEntity(req, request); err != nil {
		api.HandleBadRequest(resp, req, err)
		return
	}
	token, err := h.GetUserServiceAccountToken(req.Request.Context(), owner)
	if err != nil {
		klog.Error("Failed to get user service account token: ", err)
		api.HandleError(resp, req, err)
		return
	}

	name, amPtr, ok := h.loadAuthorizedLifecycleAM(req.Request.Context(), req, resp, app, owner)
	if !ok {
		return
	}
	am := *amPtr
	if blockIfRequestPending(resp, req, &am, v1alpha1.ResumeOp) {
		return
	}
	if !domain.DefaultTable.AllowsOp(am.Status.State, v1alpha1.ResumeOp) {
		api.HandleBadRequest(resp, req,
			fmt.Errorf("%s operation is not allowed for %s state", v1alpha1.ResumeOp, am.Status.State))
		return
	}

	var appCfg *appcfg.ApplicationConfig
	if err = json.Unmarshal([]byte(am.Spec.Config), &appCfg); err != nil {
		klog.Errorf("unmarshal to appConfig failed %v", err)
		api.HandleError(resp, req, err)
		return
	}

	// Pre-side-effect 1: unified resume-time resource gate. See
	// validation.ResumePressureValidators for the specific rules.
	// Failure returns a 400 with the RequirementResp envelope
	// (legacy shape preserved so existing clients keep parsing).
	ctx := h.withLiveMemory(req.Request.Context())
	decision, err := validation.Run(ctx, validation.Input{
		Client:    h.ctrlClient,
		AppConfig: appCfg,
		Op:        v1alpha1.ResumeOp,
		Token:     token,
	}, validation.ResumePressureValidators()...)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	if !decision.OK {
		resp.WriteHeaderAndEntity(http.StatusBadRequest, api.RequirementResp{
			Response: api.Response{Code: 400},
			Resource: decision.Resource.String(),
			Message:  decision.Message,
			Reason:   decision.Reason.String(),
		})
		return
	}

	isAdmin, err := kubesphere.IsAdmin(req.Request.Context(), h.kubeConfig, owner)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	includeSharedServer, err := compute.ShouldIncludeSharedServerForResume(req.Request.Context(), h.ctrlClient, appCfg, isAdmin)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	// Pre-side-effect 2: MUTATING. Legacy handled the cleanup-on-
	// downstream-failure via defer + bindingAccepted bool; we
	// preserve that shape in the outer shell so
	// deliverResumeV2 stays a straightforward translator.
	templates, err := validation.PendingPodTemplates(ctx, h.ctrlClient, appCfg, includeSharedServer)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	req.Request = req.Request.WithContext(ctx)
	if !checkSubmissionMemory(req, resp, validation.Input{AppConfig: appCfg, PodTemplates: templates, Op: v1alpha1.ResumeOp}) {
		return
	}
	bindingResult, err := h.resumeBinding(ctx, appCfg, request, includeSharedServer, false)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	switch bindingResult.Status {
	case compute.BindingApplyStatusRequired:
		api.HandleFailedCheck(resp, api.CheckTypeComputeBindingRequired, ComputeBindingFailedCheck{
			Availability: bindingResult.Availability,
			Validation:   bindingResult.Validation,
			Consumer:     bindingResult.Consumer,
		})
		return
	case compute.BindingApplyStatusUnavailable:
		api.HandleFailedCheck(resp, api.CheckTypeComputeBindingUnavailable, ComputeBindingFailedCheck{
			Availability: bindingResult.Availability,
			Validation:   bindingResult.Validation,
			Consumer:     bindingResult.Consumer,
		})
		return
	case compute.BindingApplyStatusApplied, compute.BindingApplyStatusNotRequired:
	}

	// bindingAccepted mirrors legacy: only Applied is a mutation
	// that needs undo-on-failure; the other outcomes either
	// returned early above (Required/Unavailable) or are no-ops
	// (NotRequired). See legacy comment for why the flag is
	// inverted with the (bindingResult.Status != Applied) trick;
	// we make it explicit to leave less room for mis-reading.
	bindingAccepted := bindingResult.Status != compute.BindingApplyStatusApplied
	defer func() {
		if bindingAccepted {
			return
		}
		targetApp, targetOwner := bindingResult.TargetApp, bindingResult.TargetOwner
		if targetApp == "" {
			targetApp = appCfg.AppName
		}
		if targetOwner == "" {
			targetOwner = appCfg.OwnerName
		}
		if cleanupErr := compute.DeleteAllocationsForApp(req.Request.Context(), h.ctrlClient, targetApp, targetOwner); cleanupErr != nil {
			klog.Warningf("cleanup compute allocation for failed resume %s failed: %v", appCfg.AppName, cleanupErr)
		}
	}()

	if err := h.deliverResumeV2(req.Request.Context(), req, resp, name, amPtr, app, includeSharedServer); err != nil {
		// Leave bindingAccepted=false so the deferred cleanup
		// undoes ApplyBindingSelection.
		return
	}
	bindingAccepted = true
}

// deliverResumeV2 is the pure translator step. Extracted so unit
// tests can exercise it without stubbing validation.Run /
// compute.ShouldIncludeSharedServerForResume /
// compute.ApplyBindingSelection.
//
// Returns an error (not just writes to resp) so the outer shell
// can decide whether to run the deferred compute-cleanup. Nil on
// success; non-nil on Patch or (defensive) AllowsOp
// failure.
func (h *Handler) deliverResumeV2(
	ctx context.Context,
	req *restful.Request,
	resp *restful.Response,
	name string,
	amPtr *v1alpha1.ApplicationManager,
	app string,
	includeSharedServer bool,
) error {
	am := *amPtr

	// Defensive re-check: the outer shell already validated the
	// state, but the load-through-patch window could have raced
	// with an unrelated state change. Duplicating the guard here
	// is cheap and keeps deliverResumeV2 usable as a stand-alone
	// unit-test target.
	if blockIfRequestPending(resp, req, &am, v1alpha1.ResumeOp) {
		if pending, ok := domain.UnconsumedOperation(&am); ok {
			return explainRequestPending(pending, v1alpha1.ResumeOp)
		}
		if reusedID, ok := reusedOperationRequestID(req, &am); ok {
			return explainReusedOperationRequestID(reusedID)
		}
		return explainRequestPending(am.Spec.OpType, v1alpha1.ResumeOp)
	}
	if !domain.DefaultTable.AllowsOp(am.Status.State, v1alpha1.ResumeOp) {
		err := fmt.Errorf("%s operation is not allowed for %s state", v1alpha1.ResumeOp, am.Status.State)
		api.HandleBadRequest(resp, req, err)
		return err
	}

	patched := am.DeepCopy()
	patched.Spec.OpType = v1alpha1.ResumeOp
	if patched.Annotations == nil {
		patched.Annotations = make(map[string]string)
	}
	// Retire the stop marker left on existing apps by older controllers.
	delete(patched.Annotations, api.AppStopByControllerDuePendingPod)
	patched.Annotations[api.AppResumeAllKey] = fmt.Sprintf("%t", includeSharedServer)
	var opID string
	patched.Annotations, opID = stampDurableOperationRequest(patched.Annotations, req)
	if err := h.ctrlClient.Patch(ctx, patched, client.MergeFrom(&am)); err != nil {
		api.HandleError(resp, req, err)
		return err
	}

	resp.WriteAsJson(api.InstallationResponse{
		Response: api.Response{Code: api.CodeSuccess},
		Data:     api.InstallationResponseData{UID: app, OpID: opID},
	})
	return nil
}
