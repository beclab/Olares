package handlers

import (
	"errors"
	"net/http"

	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/utils"
	"github.com/gofiber/fiber/v2"
	"k8s.io/klog/v2"
)

// GetLauncherApps answers what the machine's own display lists besides the
// Olares desktop. Read only.
func (h *Handlers) GetLauncherApps(ctx *fiber.Ctx) error {
	apps, err := utils.ListLauncherApps(ctx.Context(), ownerOfThisOlares())
	if err != nil {
		klog.Error("list launcher apps error, ", err)
		return h.ErrJSON(ctx, http.StatusServiceUnavailable, err.Error())
	}
	return h.OkJSON(ctx, "", apps)
}

type launcherAppReq struct {
	Name   string `json:"name"`
	Action string `json:"action"`
}

// PostLauncherApp starts, stops or restarts one application of the owner that
// the display lists. app-service has accepted it when this answers.
func (h *Handlers) PostLauncherApp(ctx *fiber.Ctx) error {
	var req launcherAppReq
	if err := h.ParseBody(ctx, &req); err != nil {
		return h.ErrJSON(ctx, http.StatusBadRequest, err.Error())
	}
	switch req.Action {
	case utils.StartLauncherApp, utils.StopLauncherApp, utils.RestartLauncherApp:
	default:
		return h.ErrJSON(ctx, http.StatusBadRequest, "the action is start, stop or restart")
	}
	if snap, _ := currentStateSnapshot(); snap.TerminusState != state.TerminusRunning {
		return h.ErrJSON(ctx, http.StatusConflict, "applications can be started and stopped while Olares is running")
	}
	err := utils.OperateLauncherApp(ctx.Context(), ownerOfThisOlares(), req.Name, req.Action)
	var refused *utils.AppRefusedError
	switch {
	case errors.Is(err, utils.ErrNoLauncherApp):
		return h.ErrJSON(ctx, http.StatusNotFound, err.Error())
	case errors.As(err, &refused):
		return h.ErrJSON(ctx, http.StatusUnprocessableEntity, refused.Error())
	case err != nil:
		klog.Errorf("%s %s error, %v", req.Action, req.Name, err)
		return h.ErrJSON(ctx, http.StatusBadGateway, err.Error())
	}
	return h.OkJSON(ctx, "", nil)
}

// GetClusterUsage answers how busy the cluster is, for the machine's own
// display. Read only.
func (h *Handlers) GetClusterUsage(ctx *fiber.Ctx) error {
	usage, err := utils.GetClusterUsage(ctx.Context())
	if err != nil {
		klog.V(4).Info("read cluster usage error, ", err)
		return h.ErrJSON(ctx, http.StatusServiceUnavailable, err.Error())
	}
	return h.OkJSON(ctx, "", usage)
}
