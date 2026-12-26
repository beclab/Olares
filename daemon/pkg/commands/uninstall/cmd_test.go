package uninstall

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/commands"
)

// What is left of an installation that failed has no INSTALL_LOCK, which must
// not make a removal that failed look like one that worked.
func TestHowTheCommandEndedCounts(t *testing.T) {
	for name, c := range map[string]struct {
		script    string
		installed bool
		removed   bool
	}{
		"worked":                         {"exit 0", false, true},
		"failed":                         {"exit 1", false, false},
		"left the lock":                  {"exit 0", true, false},
		"left something running":         {"sleep 20 & exit 0", false, true},
		"worked after a line in the log": {"sleep 3; exit 0", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for path, value := range map[*string]string{
				&commands.INSTALLING_PID_FILE: "installing.pid", &commands.UNINSTALLING_PID_FILE: "uninstalling.pid",
				&commands.INSTALL_LOCK: ".installed", &commands.INSTALL_FAILED_MARK: ".install-failed",
				&commands.REMOVAL_MARK: "mark/uninstalling", &commands.COMMAND_BASE_DIR: "",
			} {
				before := *path
				*path = filepath.Join(dir, value)
				t.Cleanup(func() { *path = before })
			}
			if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte("#!/bin/sh\n"+c.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			if c.installed {
				if err := os.WriteFile(commands.INSTALL_LOCK, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			state.InstallationFailed()
			if !commands.FailedInstallMarked() {
				t.Fatal("the failed installation is not remembered")
			}

			if _, err := New().Execute(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
			want := state.Failed
			if c.removed {
				want = state.Completed
			}
			for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				state.TerminusStateMu.Lock()
				got, install := state.CurrentState.UninstallingState, state.CurrentState.InstallingState
				state.TerminusStateMu.Unlock()
				if got == want {
					if c.removed != (install == "") {
						t.Errorf("installing: %q", install)
					}
					break
				}
				if time.Now().After(end) {
					t.Fatalf("%q, want %q", got, want)
				}
			}
			if commands.RemovalMarked() == c.removed || commands.FailedInstallMarked() == c.removed {
				t.Errorf("marks: removal %v, installation %v", commands.RemovalMarked(), commands.FailedInstallMarked())
			}
		})
	}
}
