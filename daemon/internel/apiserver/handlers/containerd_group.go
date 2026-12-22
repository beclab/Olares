package handlers

import (
	"github.com/beclab/Olares/daemon/internel/apiserver/server"
	"github.com/gofiber/fiber/v2"
	"k8s.io/klog/v2"
)

func init() {
	s := server.API
	containerd := s.App.Group("containerd")

	admin := func(f fiber.Handler) fiber.Handler { return handlers.RequireAuthorization(handlers.RequireAdmin(f)) }
	master := func(f fiber.Handler) fiber.Handler { return admin(handlers.RequireMaster(f)) }

	// Node-level registry config (containerd v3 certs.d/hosts.toml).
	containerd.Get("/registries", admin(handlers.ListRegistries))

	registry := containerd.Group("registry")
	registry.Get("/sync", master(handlers.registrySync))
	configs := registry.Group("configs")
	configs.Post("/:registry/test", master(handlers.testRegistryConnection))
	configs.Post("/:registry/retry", master(handlers.retryImageSource))
	configs.Get("/", admin(handlers.GetRegistryConfigs))
	// The greedy fallback also accepts an unescaped scheme containing slashes.
	for _, path := range []string{"/:registry", "/+"} {
		configs.Get(path, master(handlers.registryConfig))
		configs.Put(path, master(handlers.registryConfig))
		configs.Delete(path, master(handlers.registryConfig))
	}

	image := containerd.Group("images")
	image.Get("/", admin(handlers.ListImages))
	image.Delete("/:image", admin(handlers.DeleteImage))
	image.Post("/prune", admin(handlers.PruneImages))

	containerd.Post("/node-action", admin(handlers.nodeRegistryAction))
	nodes := containerd.Group("/nodes/:node/images")
	nodes.Get("/", master(handlers.clusterImage("list")))
	nodes.Delete("/:image", master(handlers.clusterImage("delete")))
	nodes.Post("/prune/preview", master(handlers.clusterImage(prunePreviewAction)))
	nodes.Post("/prune", master(handlers.clusterImage(pruneConfirmedAction)))
	klog.V(8).Info("containerd handlers initialized")
}
