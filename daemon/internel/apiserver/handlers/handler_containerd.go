package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/beclab/Olares/daemon/pkg/containerd"
	"github.com/gofiber/fiber/v2"
	"k8s.io/klog/v2"
)

// Legacy image routes address the local runtime. Registry writes on the master
// commit the cluster configuration and report each node’s reconciliation result.

func (h *Handlers) ListRegistries(ctx *fiber.Ctx) error {
	configs, err := registryConfigs(ctx)
	if err != nil {
		return registryConfigError(h, ctx, err)
	}
	registries, err := containerd.ListRegistries(ctx, configs)
	if err != nil {
		klog.Error("list registries error, ", err)
		return h.ErrJSON(ctx, http.StatusInternalServerError, err.Error())
	}
	return h.OkJSON(ctx, "success", registries)
}

func (h *Handlers) ListImages(ctx *fiber.Ctx) error {
	registry := ctx.Query("registry")
	images, err := containerd.ListImages(ctx, registry)
	if err != nil {
		klog.Error("list images error, ", err)
		return h.ErrJSON(ctx, http.StatusInternalServerError, err.Error())
	}
	return h.OkJSON(ctx, "success", images)
}

func (h *Handlers) DeleteImage(ctx *fiber.Ctx) error {
	if err := containerd.DeleteImage(ctx); err != nil {
		return registryConfigError(h, ctx, err)
	}
	return h.OkJSON(ctx, "success")
}

func (h *Handlers) PruneImages(ctx *fiber.Ctx) error {
	res, err := containerd.PruneImages(ctx)
	if err != nil {
		klog.Error("prune images error, ", err)
		return h.ErrJSON(ctx, http.StatusInternalServerError, err.Error())
	}
	return h.OkJSON(ctx, "success", res)
}

func registryConfigs(c *fiber.Ctx) (map[string]*containerd.RegistryConfig, error) {
	client, err := imageSourceClient()
	if err != nil {
		return nil, fiber.NewError(503, nodeDirectoryUnavailable)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 5*time.Second)
	defer cancel()
	configs, err := containerd.ClusterRegistryConfigs(ctx, client)
	if err != nil {
		return nil, fiber.NewError(503, "cannot read image source configuration")
	}
	return configs, nil
}

func (h *Handlers) GetRegistryConfigs(ctx *fiber.Ctx) error {
	configs, err := registryConfigs(ctx)
	if err != nil {
		return registryConfigError(h, ctx, err)
	}
	return h.OkJSON(ctx, "success", configs)
}

// The legacy config response keeps server, endpoint, skip_verify and has_auth
// at their original location. Cluster-aware clients can also inspect each node.
func (h *Handlers) registryConfig(c *fiber.Ctx) error {
	registry, err := containerd.RequestRegistryName(c)
	if err != nil {
		return registryConfigError(h, c, err)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 50*time.Second)
	defer cancel()
	c.SetUserContext(ctx)
	action := "mirror-status"
	if c.Method() != http.MethodGet {
		client, err := imageSourceClient()
		if err != nil {
			return h.ErrJSON(c, 503, nodeDirectoryUnavailable)
		}
		remove := c.Method() == http.MethodDelete
		if err := containerd.ChangeClusterRegistry(c.UserContext(), client, registry, c.Body(), remove); err != nil {
			return registryConfigError(h, c, err)
		}
		var fields map[string]json.RawMessage
		if remove || (json.Unmarshal(c.Body(), &fields) == nil && len(fields) > 0) {
			action = "reconcile"
		}
	}
	report, err := mirrorResults(c, nodeRegistryRequest{Action: action, Registry: registry})
	if err != nil {
		return registryConfigError(h, c, err)
	}
	if c.Method() == http.MethodDelete {
		return h.OkJSON(c, "success", report)
	}
	config := report.config
	if config == nil {
		config, err = containerd.RegistryDefaults(registry)
	}
	if err != nil {
		return registryConfigError(h, c, err)
	}
	return h.OkJSON(c, "success", struct {
		*containerd.RegistryConfig
		mirrorResponse
	}{config, report})
}

func registryConfigError(h *Handlers, ctx *fiber.Ctx, err error) error {
	code := http.StatusInternalServerError
	if e, ok := err.(*fiber.Error); ok {
		code = e.Code
	}
	return h.ErrJSON(ctx, code, err.Error())
}
