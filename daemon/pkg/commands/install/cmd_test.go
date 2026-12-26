package install

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beclab/Olares/daemon/pkg/cli"
	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/commands"
)

// The state is looked at before each request, which both can pass.
func TestOneInstallationAtATime(t *testing.T) {
	dir := t.TempDir()
	for path, name := range map[*string]string{
		&commands.INSTALLING_PID_FILE: "installing.pid", &commands.INSTALL_LOCK: ".installed", &commands.INSTALL_FAILED_MARK: ".install-failed",
		&commands.COMMAND_BASE_DIR: "", &commands.LOG_FILE: "install.log",
	} {
		before := *path
		*path = filepath.Join(dir, name)
		t.Cleanup(func() { *path = before })
	}
	count := filepath.Join(dir, "count")
	script := []byte("#!/bin/sh\n[ \"$1\" = install ] || exit 0\necho x >> " + count + "\nsleep 60\ntrue\n")
	if _, err := os.Stat(cli.TERMINUS_CLI); err == nil {
		t.Skip("there is a real olares-cli here")
	}
	if err := os.WriteFile(cli.TERMINUS_CLI, script, 0o755); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Remove(cli.TERMINUS_CLI) })
	stop := func() {
		if err := commands.StopCLI(commands.INSTALLING_PID_FILE, "install", time.Second); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(stop)

	try := func() int {
		state.TerminusStateMu.Lock()
		var requests sync.WaitGroup
		results := make(chan error, 3)
		for range cap(results) {
			requests.Go(func() {
				_, err := New().Execute(context.Background(), &Param{Username: "alice", Password: "x"})
				results <- err
			})
		}
		time.Sleep(50 * time.Millisecond)
		state.TerminusStateMu.Unlock()
		requests.Wait()
		close(results)
		accepted := 0
		for err := range results {
			if err == nil {
				accepted++
			}
		}
		time.Sleep(300 * time.Millisecond)
		return accepted
	}
	started := func() int { raw, _ := os.ReadFile(count); return strings.Count(string(raw), "x") }

	if accepted := try(); accepted != 1 || started() != 1 {
		t.Errorf("accepted %d, started %d", accepted, started())
	}
	if !commands.FailedInstallMarked() {
		t.Error("the one that runs lost its mark")
	}
	stop()

	// One that somebody runs by hand counts as well.
	byHand := exec.Command(cli.TERMINUS_CLI, "install")
	if err := byHand.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = byHand.Process.Kill(); _ = byHand.Wait() })
	time.Sleep(300 * time.Millisecond)
	if accepted := try(); accepted != 0 || started() != 2 {
		t.Errorf("next to one by hand: accepted %d, started %d", accepted, started())
	}
}
