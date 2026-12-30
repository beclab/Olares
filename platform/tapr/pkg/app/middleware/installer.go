package middleware

import (
	"bytetrade.io/web3os/tapr/pkg/constants"
	"github.com/gofiber/fiber/v2"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Only the installer can select the tenant on this route. PeekAll reuses
// its result buffer, so consume each value before reading the next header.
func Installer(c *fiber.Ctx) error {
	h := &c.Request().Header
	owners := h.PeekAll(constants.WsHeaderBflUser)
	if len(owners) > 1 || len(owners) == 1 && (len(owners[0]) > 51 || len(validation.IsDNS1123Label(string(owners[0]))) != 0) {
		return fiber.ErrForbidden
	}
	peers := h.PeekAll("L5d-Client-Id")
	if c.Method() != "POST" || c.OriginalURL() != "/middleware/v1/request/info" ||
		len(peers) != 1 || string(peers[0]) != "app-service.os-framework.serviceaccount.identity.os-mesh.cluster.local" ||
		len(h.PeekAll("Authorization"))+len(h.PeekAll("Cookie"))+len(h.PeekAll("X-Authorization")) != 0 {
		return fiber.ErrForbidden
	}
	return c.Next()
}

// The same-port middleware API also serves the installer. Do not let
// another meshed client choose an administrator via X-Bfl-User.
func DesktopPeer(c *fiber.Ctx) error {
	h := &c.Request().Header
	owners := h.PeekAll(constants.WsHeaderBflUser)
	if len(owners) != 1 || len(owners[0]) > 51 || len(validation.IsDNS1123Label(string(owners[0]))) != 0 {
		return fiber.ErrForbidden
	}
	want := "system-frontend.user-space-" + string(owners[0]) + ".serviceaccount.identity.os-mesh.cluster.local"
	peers := h.PeekAll("L5d-Client-Id")
	if len(peers) != 1 || string(peers[0]) != want || len(h.PeekAll("Authorization"))+len(h.PeekAll("Cookie"))+len(h.PeekAll("X-Authorization")) != 0 {
		return fiber.ErrForbidden
	}
	return c.Next()
}

func DesktopInventory(c *fiber.Ctx) error {
	if c.Method() != "GET" {
		return fiber.ErrForbidden
	}
	switch c.OriginalURL() {
	case "/middleware/v1/list", "/middleware/v1/requests", "/middleware/v1/requests/summary":
		return DesktopPeer(c)
	default:
		return fiber.ErrForbidden
	}
}
