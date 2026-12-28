package handlers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/beclab/Olares/daemon/internel/client"
	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/commands"
	changehost "github.com/beclab/Olares/daemon/pkg/commands/change_host"
	disableappoverlaygateway "github.com/beclab/Olares/daemon/pkg/commands/disable_app_overlay_gateway"
	disableoverlaygateway "github.com/beclab/Olares/daemon/pkg/commands/disable_overlay_gateway"
	enableappoverlaygateway "github.com/beclab/Olares/daemon/pkg/commands/enable_app_overlay_gateway"
	enableoverlaygateway "github.com/beclab/Olares/daemon/pkg/commands/enable_overlay_gateway"
	"github.com/beclab/Olares/daemon/pkg/commands/reboot"
	"github.com/beclab/Olares/daemon/pkg/commands/shutdown"
	"github.com/beclab/Olares/daemon/pkg/commands/uninstall"
	"github.com/beclab/Olares/daemon/pkg/utils"
	"github.com/gofiber/fiber/v2"
	"golang.org/x/sys/unix"
	"k8s.io/klog/v2"
)

// DisplaySocket is where node-display asks for what somebody confirmed on the
// machine's own display, without the owner's signature.
//
// It is a socket of its own rather than an exception on port 18088, which every
// machine on the network, every pod and every process here can reach. Only root
// can open this one, and root needs nobody's signature to restart the machine.
// Who is standing at the display is for node-display to say.
const DisplaySocket = "/run/olaresd/display.sock"

// ServeDisplay answers on the socket until ctx is done.
func (h *Handlers) ServeDisplay(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// No moment in which others could connect, whatever the directory allows.
	mask := unix.Umask(0o177)
	listener, err := net.Listen("unix", path)
	unix.Umask(mask)
	if err != nil {
		return err
	}
	app := h.displayApp()
	go func() {
		<-ctx.Done()
		_ = app.Shutdown()
	}()
	return app.Listener(&rootListener{listener})
}

func (h *Handlers) displayApp() *fiber.App {
	app := fiber.New(fiber.Config{DisableStartupMessage: true})

	app.Post("/command/reboot", h.WaitServerRunning(h.runAtDisplay(h.PostReboot, reboot.New)))
	app.Post("/command/shutdown", h.WaitServerRunning(h.runAtDisplay(h.PostShutdown, shutdown.New)))
	app.Post("/command/change-host", h.WaitServerRunning(h.RunCommand(h.PostChangeHost, changehost.New)))
	app.Post("/command/uninstall", h.withoutUserData(
		h.WaitServerRunning(h.runAtDisplay(h.PostTerminusUninstall, uninstall.New))))

	app.Get("/system/overlay-gateway-status/:user", h.asOwner(h.RequireMaster(h.GetOverlayGatewayStatus)))
	app.Post("/command/enable-overlay-gateway", h.asOwner(h.RequireMaster(
		h.WaitServerRunning(h.RunCommand(h.EnableOverlayGateway, enableoverlaygateway.New)))))
	app.Post("/command/disable-overlay-gateway", h.asOwner(h.RequireMaster(
		h.WaitServerRunning(h.RunCommand(h.DisableOverlayGateway, disableoverlaygateway.New)))))
	app.Post("/command/enable-app-overlay-gateway", h.asOwner(h.RequireMaster(
		h.WaitServerRunning(h.RunCommand(h.EnableAppOverlayGateway, enableappoverlaygateway.New)))))
	app.Post("/command/disable-app-overlay-gateway", h.asOwner(h.RequireMaster(
		h.WaitServerRunning(h.RunCommand(h.DisableAppOverlayGateway, disableappoverlaygateway.New)))))
	app.Post("/command/launcher-app", h.asOwner(h.RequireMaster(h.WaitServerRunning(h.PostLauncherApp))))
	return app
}

// wayOut is what the display may do in addition while an installation or a
// removal hangs. The display itself is locked for the first 60 minutes, and
// then offers these.
var wayOut = map[state.TerminusState][]commands.Operations{
	state.Installing:   {commands.Uninstall},
	state.Uninstalling: {commands.Uninstall, commands.Reboot, commands.Shutdown},
}

func (h *Handlers) runAtDisplay(next func(*fiber.Ctx, commands.Interface) error, cmdNew func() commands.Interface) fiber.Handler {
	usual := h.RunCommand(next, cmdNew)
	return func(ctx *fiber.Ctx) error {
		cmd := cmdNew()
		if snap, _ := currentStateSnapshot(); slices.Contains(wayOut[snap.TerminusState], cmd.OperationName()) {
			return next(ctx, cmd)
		}
		return usual(ctx)
	}
}

// ownerOfThisOlares is the owner's name without the domain, empty while unknown.
func ownerOfThisOlares() string {
	snap, _ := currentStateSnapshot()
	if snap.TerminusName == nil {
		return ""
	}
	name, _, _ := strings.Cut(strings.TrimSpace(*snap.TerminusName), "@")
	return name
}

// asOwner has the handlers that act for a user act for the owner. A name in the
// request that is not the owner's is still refused by them.
func (h *Handlers) asOwner(next fiber.Handler) fiber.Handler {
	return func(ctx *fiber.Ctx) error {
		name := ownerOfThisOlares()
		if name == "" {
			return h.ErrJSON(ctx, http.StatusConflict, "cannot determine the owner of this Olares")
		}
		ctx.Context().SetUserValue(client.USER_CONTEXT, &utils.ValidToken{Username: name, Groups: []string{utils.Owner}})
		return next(ctx)
	}
}

// withoutUserData admits taking Olares off this machine when it is a worker,
// when Olares was never activated, or when it was already being taken off.
// Taking it off an activated control plane node deletes everybody's files, which
// still takes the owner's signature.
func (h *Handlers) withoutUserData(next fiber.Handler) fiber.Handler {
	return func(ctx *fiber.Ctx) error {
		snap, _ := currentStateSnapshot()
		switch snap.TerminusState {
		case state.InstallFailed, state.Uninitialized, state.Initializing, state.InitializeFailed,
			// Trying again is not a new decision: the first try was signed for.
			state.Uninstalling:
			return next(ctx)
		case state.Installing, state.NetworkNotReady:
			// Which of the above it would be is not looked into without a network.
			// And pods that are slow to start right after an installation count
			// as installing, when somebody may have activated it already.
			if state.Unfinished(&snap) {
				return next(ctx)
			}
		}
		if state.IsWorker(&snap) || snap.UninstallingState == state.Failed {
			return next(ctx)
		}
		return h.ErrJSON(ctx, http.StatusForbidden, "removing an activated Olares takes the signature of its owner")
	}
}

// rootListener drops connections of other users. The permissions of the socket
// already do; this does not depend on them.
type rootListener struct{ net.Listener }

func (l *rootListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if uid, err := peerUID(conn); err != nil || uid != 0 {
			klog.Warningf("display socket: refused uid %d, %v", uid, err)
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}
