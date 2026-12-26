package state

import (
	"path/filepath"
	"testing"

	"github.com/beclab/Olares/daemon/pkg/commands"
)

func removalForTest(t *testing.T) {
	TerminusStateMu.Lock()
	state, mark := CurrentState, commands.REMOVAL_MARK
	commands.REMOVAL_MARK = filepath.Join(t.TempDir(), "olares", "uninstalling")
	t.Cleanup(func() {
		CurrentState, commands.REMOVAL_MARK = state, mark
		TerminusStateMu.Unlock()
	})
}

func TestForgetFailedRemoval(t *testing.T) {
	removalForTest(t)
	for from, want := range map[ProcessingState]ProcessingState{Failed: "", InProgress: InProgress, Completed: Completed} {
		CurrentState.UninstallingState = from
		if forgetFailedRemoval(); CurrentState.UninstallingState != want {
			t.Errorf("%q became %q", from, CurrentState.UninstallingState)
		}
	}
}

// A machine that restarts, or loses its power, halfway through a removal has to
// offer to finish it, until Olares is gone or runs again.
func TestFailedRemovalOutlivesRestart(t *testing.T) {
	removalForTest(t)
	restart := func() {
		CurrentState.UninstallingState = ""
		recallFailedRemoval()
	}
	if restart(); CurrentState.UninstallingState != "" {
		t.Errorf("without a removal: %q", CurrentState.UninstallingState)
	}
	if err := commands.MarkRemoval(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if restart(); CurrentState.UninstallingState != Failed {
			t.Errorf("after a restart: %q", CurrentState.UninstallingState)
		}
	}
	// The next try is not a failure.
	CurrentState.UninstallingState = InProgress
	if recallFailedRemoval(); CurrentState.UninstallingState != InProgress {
		t.Errorf("while trying again: %q", CurrentState.UninstallingState)
	}
	restart()
	forgetFailedRemoval()
	if restart(); CurrentState.UninstallingState != "" || commands.RemovalMarked() {
		t.Errorf("after Olares ran again: %q", CurrentState.UninstallingState)
	}
}

// Parts of an installation that failed stay what they are until somebody
// clears them away, also when olaresd or the machine restarts.
func TestFailedInstallationOutlivesRestart(t *testing.T) {
	removalForTest(t)
	mark := commands.INSTALL_FAILED_MARK
	commands.INSTALL_FAILED_MARK = filepath.Join(t.TempDir(), ".install-failed")
	t.Cleanup(func() { commands.INSTALL_FAILED_MARK = mark })
	CurrentState.InstallingState = ""
	if installationFailed() {
		t.Error("nothing failed")
	}
	if err := commands.MarkFailedInstall(); err != nil {
		t.Fatal(err)
	}
	if !installationFailed() || CurrentState.InstallingState != Failed {
		t.Errorf("after a restart: %q", CurrentState.InstallingState)
	}
}

// Without a network the machine's own display is the only way to it.
func TestNoNetwork(t *testing.T) {
	for name, allowed := range map[commands.Operations]bool{
		commands.ConnectWifi: true, commands.Reboot: true, commands.Shutdown: true, commands.ChangeHost: true,
		commands.Install: false, commands.Uninstall: false,
	} {
		if err := ValidateOp(NetworkNotReady, &commands.Operation{Name: name}); (err == nil) != allowed {
			t.Errorf("%s: %v", name, err)
		}
	}
}
