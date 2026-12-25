package handlers

import (
	"github.com/beclab/Olares/daemon/internel/apiserver/server"
	"k8s.io/klog/v2"
)

func init() {
	s := server.API
	system := s.App.Group("system")
	system.Get("/status", handlers.RequireLocal(handlers.GetTerminusState))
	system.Get("/node-status", handlers.RequireAuthorizationOrOwnerSignature(handlers.RequireLocal(handlers.GetNodeStatus)))
	system.Get("/ifs", handlers.RequireLocal(handlers.GetNetIfs))
	system.Get("/launcher-apps", handlers.RequireLocal(handlers.GetLauncherApps))
	system.Get("/usage", handlers.RequireLocal(handlers.GetClusterUsage))
	system.Get("/thunderbolt", handlers.RequireLocal(handlers.GetThunderbolt))
	system.Get("/cluster-operation", handlers.RequireMaster(handlers.RequireLocal(handlers.GetLatestClusterOperation)))
	system.Get("/list-aps", handlers.RequireLocal(handlers.GetListAPs))
	system.Get("/hosts-file", handlers.RequireMaster(handlers.RequireLocal(handlers.GetHostsfile)))
	system.Post("/hosts-file", handlers.RequireMaster(handlers.RequireLocal(handlers.PostHostsfile)))
	system.Get("/mounted-usb", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedUsb)))
	system.Get("/mounted-hdd", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedHdd)))
	system.Get("/mounted-smb", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedSmb)))
	system.Get("/mounted-path", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedPath)))
	system.Get("/mounted-usb-incluster", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedUsbInCluster)))
	system.Get("/mounted-hdd-incluster", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedHddInCluster)))
	system.Get("/mounted-smb-incluster", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedSmbInCluster)))
	system.Get("/mounted-path-incluster", handlers.RequireMaster(handlers.RequireLocal(handlers.GetMountedPathInCluster)))
	system.Get("/1.0/name/:olaresName", handlers.RequireLocal(handlers.ResolveOlaresName))
	system.Post("/checkjws", handlers.RequireLocal(handlers.CheckJWS))
	system.Get("/check-ssh-password", handlers.RequireLocal(handlers.CheckDefaultSSHPwd))
	system.Get("/overlay-gateway-status/:user", handlers.RequireAuthorization(handlers.RequireMaster(handlers.RequireLocal(handlers.GetOverlayGatewayStatus))))

	klog.V(8).Info("system handlers initialized")
}
