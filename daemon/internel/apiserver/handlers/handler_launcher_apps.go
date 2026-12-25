package handlers

import (
	"net/http"

	"github.com/beclab/Olares/daemon/pkg/utils"
	"github.com/gofiber/fiber/v2"
	"k8s.io/klog/v2"
)

// GetLauncherApps answers what the machine's own display lists besides the
// Olares desktop. Read only.
func (h *Handlers) GetLauncherApps(ctx *fiber.Ctx) error {
	apps, err := utils.ListLauncherApps(ctx.Context())
	if err != nil {
		klog.Error("list launcher apps error, ", err)
		return h.ErrJSON(ctx, http.StatusServiceUnavailable, err.Error())
	}
	return h.OkJSON(ctx, "", apps)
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
