package apiserver

import (
	"context"
	"fmt"
	"net/http"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/compute/validation"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	"github.com/emicklei/go-restful/v3"
)

// ConsumerModeSelectCheck asks the caller to choose a mode for the listed
// consumers and resubmit with selectedGpuTypes.
type ConsumerModeSelectCheck struct {
	Consumers []compute.ConsumerPlan `json:"consumers"`
	Pending   []string               `json:"pending"`
}

// selectConsumerModes fills appCfg.SelectedGpuTypes, writing the response
// itself and returning false when the install cannot go on.
func (h *Handler) selectConsumerModes(req *restful.Request, resp *restful.Response, appCfg *appcfg.ApplicationConfig, requested map[string]string) bool {
	ctx := req.Request.Context()
	if err := compute.RequireConsumerAwareHAMI(ctx, h.ctrlClient); err != nil {
		api.HandleBadRequest(resp, req, err)
		return false
	}
	chosen, pending, err := compute.AutoSelectConsumerModes(ctx, h.ctrlClient, appCfg, requested)
	if err != nil {
		api.HandleBadRequest(resp, req, err)
		return false
	}
	if len(pending) > 0 {
		plans, err := compute.BuildConsumerInstallPlans(ctx, h.ctrlClient, appCfg)
		if err != nil {
			api.HandleError(resp, req, err)
			return false
		}
		api.HandleFailedCheck(resp, api.CheckTypeComputeModeSelect, ConsumerModeSelectCheck{Consumers: plans, Pending: pending})
		return false
	}
	appCfg.SelectedGpuTypes = chosen
	return true
}

func (h *Handler) withLiveMemory(ctx context.Context) context.Context {
	if h.admissionSample == nil {
		return apputils.NewAdmissionSampler(h.kubeConfig)(ctx)
	}
	return h.admissionSample(ctx)
}

func checkSubmissionMemory(req *restful.Request, resp *restful.Response, in validation.Input) bool {
	decision, err := validation.CheckMemoryHeadroom(req.Request.Context(), in)
	if err != nil {
		api.HandleError(resp, req, err)
		return false
	}
	if !decision.OK {
		resp.WriteHeaderAndEntity(http.StatusBadRequest, api.RequirementResp{
			Response: api.Response{Code: http.StatusBadRequest}, Resource: decision.Resource.String(),
			Reason: decision.Reason.String(), Message: decision.Message,
		})
	}
	return decision.OK
}

// resumeBinding applies (or, with dryRun, only checks) the compute binding a
// resume body carries.
func (h *Handler) resumeBinding(ctx context.Context, appCfg *appcfg.ApplicationConfig, request *ResumeRequest, includeSharedServer, dryRun bool) (*compute.BindingApplyResult, error) {
	if len(request.ComputeBindings) == 0 {
		if dryRun {
			return compute.ValidateBindingForResume(ctx, h.ctrlClient, appCfg, request.ComputeBinding, includeSharedServer)
		}
		return compute.ApplyBindingSelection(ctx, h.ctrlClient, appCfg, request.ComputeBinding, includeSharedServer)
	}
	if !appCfg.HasGPUConsumers() {
		return nil, fmt.Errorf("computeBindings is only accepted for apps declaring workload accelerators")
	}
	if len(request.ComputeBinding) > 0 {
		return nil, fmt.Errorf("send either computeBinding or computeBindings, not both")
	}
	if dryRun {
		return compute.ValidateConsumerBindings(ctx, h.ctrlClient, appCfg, request.ComputeBindings)
	}
	return compute.ApplyConsumerBindings(ctx, h.ctrlClient, appCfg, request.ComputeBindings)
}
