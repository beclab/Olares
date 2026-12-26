package handlers

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	clistate "github.com/beclab/Olares/cli/pkg/daemon/state"
	"github.com/beclab/Olares/daemon/internel/apiserver/server"
	"github.com/beclab/Olares/daemon/internel/client"
	"github.com/beclab/Olares/daemon/pkg/commands"
	changehost "github.com/beclab/Olares/daemon/pkg/commands/change_host"
	"github.com/beclab/Olares/daemon/pkg/commands/reboot"
	"github.com/beclab/Olares/daemon/pkg/commands/uninstall"
	"github.com/beclab/Olares/daemon/pkg/utils"
	"github.com/gofiber/fiber/v2"
)

func reached(ctx *fiber.Ctx) error { return ctx.SendStatus(http.StatusTeapot) }

func ask(t *testing.T, app *fiber.App, method, path string) int {
	t.Helper()
	res, err := app.Test(httptest.NewRequest(method, path, strings.NewReader("{}")))
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode
}

func TestTakingOlaresOffWithoutASignature(t *testing.T) {
	name := "alice@olares.com"
	for _, c := range []struct {
		name  string
		state clistate.State
		want  int
	}{
		{"worker", clistate.State{TerminusState: clistate.TerminusRunning, NodeRole: "worker"}, http.StatusTeapot},
		{"worker without its control plane", clistate.State{TerminusState: clistate.SystemError, NodeRole: "worker", ClusterUnreachable: true}, http.StatusTeapot},
		{"failed installation", clistate.State{TerminusState: clistate.InstallFailed}, http.StatusTeapot},
		{"failed activation", clistate.State{TerminusState: clistate.InitializeFailed, NodeRole: "master"}, http.StatusTeapot},
		{"control plane", clistate.State{TerminusState: clistate.TerminusRunning, NodeRole: "master"}, http.StatusForbidden},
		{"broken control plane", clistate.State{TerminusState: clistate.SystemError, NodeRole: "master"}, http.StatusForbidden},
		{"being removed", clistate.State{TerminusState: clistate.Uninstalling, NodeRole: "master"}, http.StatusTeapot},
		{"half removed", clistate.State{TerminusState: clistate.SystemError, NodeRole: "master", UninstallingState: clistate.Failed}, http.StatusTeapot},
		{"role unknown", clistate.State{TerminusState: clistate.SystemError}, http.StatusForbidden},
		{"worker without a network", clistate.State{TerminusState: clistate.NetworkNotReady, NodeRole: "worker"}, http.StatusTeapot},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.state.TerminusName = &name
			withCurrentState(t, c.state, time.Now())
			app := fiber.New()
			app.Post("/", handlers.withoutUserData(reached))
			if got := ask(t, app, "POST", "/"); got != c.want {
				t.Errorf("status %d, want %d", got, c.want)
			}
		})
	}
}

// Clearing away what failed gets through every check on the way, also without a
// network, and an activated Olares does not.
func TestClearingAwayWithoutANetwork(t *testing.T) {
	name := "alice@olares.com"
	dir := t.TempDir()
	for path, file := range map[*string]string{&commands.INSTALL_LOCK: ".installed", &commands.INSTALLING_PID_FILE: "installing.pid"} {
		before := *path
		*path = filepath.Join(dir, file)
		t.Cleanup(func() { *path = before })
	}
	running := exec.Command("sh", "-c", "sleep 60; true", commands.CLIName, "install")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = running.Process.Kill(); _ = running.Wait() })
	for _, c := range []struct {
		name    string
		state   clistate.State
		lock    bool
		running bool
		want    int
	}{
		{"nothing there", clistate.State{}, false, false, http.StatusForbidden},
		{"installation failed", clistate.State{InstallingState: clistate.Failed}, false, false, http.StatusTeapot},
		{"installation hangs", clistate.State{InstallingState: clistate.InProgress}, false, true, http.StatusTeapot},
		{"installation hangs, olaresd restarted", clistate.State{}, false, true, http.StatusTeapot},
		{"removal failed", clistate.State{UninstallingState: clistate.Failed}, true, false, http.StatusTeapot},
		{"activated", clistate.State{}, true, false, http.StatusForbidden},
		{"worker", clistate.State{NodeRole: "worker"}, true, false, http.StatusTeapot},
		{"activated, something left over", clistate.State{InstallingState: clistate.Failed}, true, true, http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _ = os.Remove(commands.INSTALL_LOCK), os.Remove(commands.INSTALLING_PID_FILE)
			if c.lock {
				_ = os.WriteFile(commands.INSTALL_LOCK, nil, 0o600)
			}
			if c.running {
				_ = os.WriteFile(commands.INSTALLING_PID_FILE, []byte(strconv.Itoa(running.Process.Pid)), 0o600)
			}
			// An installation that has just ended still counts as going on while
			// its pods start, and Olares can be activated by then.
			for _, reported := range []clistate.TerminusState{clistate.NetworkNotReady, clistate.Installing} {
				c.state.TerminusState, c.state.TerminusName = reported, &name
				withCurrentState(t, c.state, time.Now())
				app := fiber.New()
				app.Post("/", handlers.withoutUserData(handlers.runAtDisplay(func(*fiber.Ctx, commands.Interface) error { return fiber.ErrTeapot }, uninstall.New)))
				if got := ask(t, app, "POST", "/"); got != c.want {
					t.Errorf("%s: status %d, want %d", reported, got, c.want)
				}
			}
		})
	}
}

// What hangs can be left at the display, and only there.
func TestWayOut(t *testing.T) {
	name := "alice@olares.com"
	reach := func(*fiber.Ctx, commands.Interface) error { return fiber.ErrTeapot }
	for _, c := range []struct {
		state clistate.TerminusState
		cmd   func() commands.Interface
		want  int
	}{
		{clistate.Installing, uninstall.New, http.StatusTeapot},
		{clistate.Uninstalling, uninstall.New, http.StatusTeapot},
		{clistate.Uninstalling, reboot.New, http.StatusTeapot},
		{clistate.Uninstalling, changehost.New, http.StatusForbidden},
		{clistate.RemovingNode, uninstall.New, http.StatusForbidden},
	} {
		withCurrentState(t, clistate.State{TerminusState: c.state, TerminusName: &name}, time.Now())
		app := fiber.New()
		app.Post("/display", handlers.runAtDisplay(reach, c.cmd))
		app.Post("/port", handlers.RunCommand(reach, c.cmd))
		if got := ask(t, app, "POST", "/display"); got != c.want {
			t.Errorf("%s while %s: %d", c.cmd().OperationName(), c.state, got)
		}
		if got := ask(t, app, "POST", "/port"); got != http.StatusForbidden {
			t.Errorf("%s while %s, on the port: %d", c.cmd().OperationName(), c.state, got)
		}
	}
}

func TestOwnerOfTheDisplay(t *testing.T) {
	var got *utils.ValidToken
	app := fiber.New()
	app.Get("/", handlers.asOwner(func(ctx *fiber.Ctx) error {
		got, _ = ctx.Context().UserValue(client.USER_CONTEXT).(*utils.ValidToken)
		return ctx.SendStatus(http.StatusOK)
	}))
	withCurrentState(t, clistate.State{}, time.Now())
	if code := ask(t, app, "GET", "/"); code != http.StatusConflict {
		t.Errorf("without an owner: %d", code)
	}
	name := "alice@olares.com"
	withCurrentState(t, clistate.State{TerminusName: &name}, time.Now())
	if code := ask(t, app, "GET", "/"); code != http.StatusOK || got == nil || got.Username != "alice" || !got.IsOwner() {
		t.Errorf("%d, %+v", code, got)
	}
}

func TestOperateLauncherApp(t *testing.T) {
	name := "alice@olares.com"
	app := fiber.New()
	app.Post("/", handlers.PostLauncherApp)
	post := func(body string) int {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode
	}
	withCurrentState(t, clistate.State{TerminusState: clistate.SystemError, TerminusName: &name}, time.Now())
	if code := post(`{"name":"windows","action":"uninstall"}`); code != http.StatusBadRequest {
		t.Errorf("another action = %d", code)
	}
	if code := post(`{"name":"windows","action":"start"}`); code != http.StatusConflict {
		t.Errorf("while something is wrong = %d", code)
	}
}

// What needs no signature on the socket still needs one on the port.
func TestThePortStillAsksForASignature(t *testing.T) {
	for _, path := range []string{"reboot", "shutdown", "change-host", "uninstall"} {
		if code := ask(t, server.API.App, "POST", "/command/"+path); code != http.StatusForbidden {
			t.Errorf("%s = %d", path, code)
		}
	}
	if code := ask(t, server.API.App, "POST", "/command/launcher-app"); code != http.StatusNotFound {
		t.Errorf("the port answers launcher-app with %d", code)
	}
	for _, path := range []string{"install", "upgrade", "ssh-password", "power-node", "cluster-operation", "launcher-app/x"} {
		if code := ask(t, handlers.displayApp(), "POST", "/command/"+path); code != http.StatusNotFound {
			t.Errorf("the socket answers %s with %d", path, code)
		}
	}
}

func TestDisplaySocketIsForRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "olaresd", "display.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- handlers.ServeDisplay(ctx, path) }()
	httpClient := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("unix", path)
	}}}
	var res *http.Response
	var err error
	for range 50 {
		if res, err = httpClient.Get("http://display/"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if os.Getuid() == 0 {
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("status %d", res.StatusCode)
		}
	} else if err == nil {
		t.Error("somebody other than root was answered")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("still answering after the end")
	}
}
