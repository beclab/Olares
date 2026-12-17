package middleware

import (
	"net"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

func TestInstallerPeer(t *testing.T) {
	const path = "/middleware/v1/request/info"
	const peer = "app-service-runtime.os-framework.serviceaccount.identity.os-mesh.cluster.local"
	app := fiber.New()
	app.Post(path, Installer, func(c *fiber.Ctx) error { return c.SendStatus(204) })
	for _, tc := range []struct {
		ip, suffix, header, value string
		status                    int
	}{
		{"127.0.0.1", "", "", "", 204},
		{"192.0.2.1", "", "", "", 403},
		{"127.0.0.1", "?other", "", "", 403},
		{"127.0.0.1", "", "L5d-Client-Id", peer, 403},
		{"127.0.0.1", "", "X-Bfl-User", "bob", 403},
		{"127.0.0.1", "", "Authorization", "Bearer fixture", 403},
		{"127.0.0.1", "", "Cookie", "user=bob", 403},
	} {
		var ctx fasthttp.RequestCtx
		var r fasthttp.Request
		r.SetRequestURI(path + tc.suffix)
		r.Header.SetMethod("POST")
		r.Header.SetHost("middleware-service.os-platform")
		r.Header.Set("L5d-Client-Id", peer)
		r.Header.Set("X-Bfl-User", "alice")
		if tc.header != "" {
			r.Header.Add(tc.header, tc.value)
		}
		ctx.Init(&r, &net.TCPAddr{IP: net.ParseIP(tc.ip)}, nil)
		app.Handler()(&ctx)
		if got := ctx.Response.StatusCode(); got != tc.status {
			t.Errorf("%s %s %s: got %d, want %d", tc.ip, tc.header, tc.suffix, got, tc.status)
		}
	}
}
