package state

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	clistate "github.com/beclab/Olares/cli/pkg/daemon/state"
	"github.com/beclab/Olares/daemon/pkg/commands"
)

func removalForTest(t *testing.T) {
	TerminusStateMu.Lock()
	state, dir := CurrentState, t.TempDir()
	t.Cleanup(func() {
		CurrentState = state
		TerminusStateMu.Unlock()
	})
	// Other packages are tested at the same time, and start an olares-cli too.
	cliName := commands.CLIName
	commands.CLIName = "olares-cli-of-this-test"
	t.Cleanup(func() { commands.CLIName = cliName })
	for _, version := range []string{"v1.12.8", "v1.12.9"} {
		if err := os.MkdirAll(filepath.Join(dir, "versions", version, "logs"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for file, name := range map[*string]string{
		&commands.REMOVAL_MARK: "olares/uninstalling", &commands.INSTALL_FAILED_MARK: ".install-failed", &commands.INSTALL_LOCK: ".installed",
		&commands.INSTALLING_PID_FILE: "installing.pid", &commands.UNINSTALLING_PID_FILE: "uninstalling.pid", &commands.CHANGINGIP_PID_FILE: "changingip.pid",
		&commands.PREV_IP_CHANGE_FAILED: ".ip_change_failed", &commands.COMMAND_BASE_DIR: "versions/v1.12.9", &k3sUnit: "k3s.service",
	} {
		before := *file
		*file = filepath.Join(dir, name)
		t.Cleanup(func() { *file = before })
	}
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

// What happens to an installation or a removal that fails, in the order the
// steps are named, with olaresd restarting after any of them.
var afterFailures = map[string]struct {
	steps          []string
	install        ProcessingState
	removal        ProcessingState
	installing     bool
	installed      bool
	beyondStarting bool
}{
	"nothing happened":                        {},
	"installation failed":                     {steps: []string{"install fails"}, install: Failed},
	"power cut while installing":              {steps: []string{"install cut off"}, install: Failed},
	"another program has the number":          {steps: []string{"install cut off", "number reused"}, install: Failed},
	"stopped to be cleared away, which fails": {steps: []string{"install starts", "removal fails"}, install: Failed, removal: Failed, beyondStarting: true},
	"cleared away by hand while it hung":      {steps: []string{"install starts", "removed by hand", "install ends"}},
	"finished":                                {steps: []string{"install starts", "installed by hand", "install ends"}, installed: true},
	"finished by hand":                        {steps: []string{"install fails", "installed by hand"}, installed: true},
	"cut off, finished by hand":               {steps: []string{"install cut off", "installed by hand"}, installed: true},
	"cleared away by hand":                    {steps: []string{"install fails", "removed by hand"}},
	"cleared away, another version by now":    {steps: []string{"install fails", "removed by hand", "another version"}},
	"another version, cleared away before":    {steps: []string{"removed by hand", "another version", "install fails"}, install: Failed},
	"another version, cleared away again":     {steps: []string{"removed by hand", "another version", "install fails", "removed by hand"}},
	"tried again by hand":                     {steps: []string{"install fails", "install by hand"}, installing: true},
	"cut off, tried again by hand":            {steps: []string{"install cut off", "install by hand"}, installing: true},
	"cleared, a new one by hand":              {steps: []string{"install fails", "removed by hand", "install by hand"}},
	"tried again by hand, worked":             {steps: []string{"install fails", "install by hand", "installed by hand", "install by hand ends"}, installed: true},
	"tried again by hand, failed":             {steps: []string{"install fails", "install by hand", "install by hand ends"}, install: Failed},
	"cut off, cleared away by hand":           {steps: []string{"install cut off", "removed by hand"}},
	"not cleared away by hand":                {steps: []string{"install fails", "removal by hand fails"}, install: Failed},
	"cleared away before, fails again":        {steps: []string{"removed by hand", "install fails"}, install: Failed},
	"cleared away twice":                      {steps: []string{"install fails", "removed by hand", "install fails", "removed by hand"}},
	"clearing away failed":                    {steps: []string{"install fails", "removal fails"}, install: Failed, removal: Failed, beyondStarting: true},
	"cut off, clearing away failed":           {steps: []string{"install cut off", "removal fails"}, install: Failed, removal: Failed, beyondStarting: true},
	"removal failed early":                    {steps: []string{"installed by hand", "removal fails"}, removal: Failed, installed: true},
	"removal failed without Kubernetes":       {steps: []string{"installed by hand", "Kubernetes removed", "removal fails"}, removal: Failed, installed: true, beyondStarting: true},
	"removal failed after the lock went":      {steps: []string{"installed by hand", "Kubernetes removed", "lock removed", "removal fails"}, removal: Failed, beyondStarting: true},
}

func TestAfterFailures(t *testing.T) {
	for name, tt := range afterFailures {
		for _, restarts := range []bool{false, true} {
			t.Run(name+", restarts "+strconv.FormatBool(restarts), func(t *testing.T) {
				removalForTest(t)
				CurrentState.InstallingState, CurrentState.UninstallingState = "", ""
				look := func() (bool, bool) {
					recallFailedRemoval()
					installing, installed, err := lookAtInstallation()
					if err != nil {
						t.Fatal(err)
					}
					return installing, installed
				}
				for i, step := range tt.steps {
					take(t, i, step)
					if restarts {
						CurrentState.InstallingState, CurrentState.UninstallingState = "", ""
					}
					look()
				}
				for range 2 {
					installing, installed := look()
					if installing && CurrentState.InstallingProgressNum != 0 {
						t.Errorf("progress of the last try: %q", CurrentState.InstallingProgress)
					}
					if CurrentState.InstallingState != tt.install || CurrentState.UninstallingState != tt.removal ||
						installing != tt.installing || installed != tt.installed || beyondStarting() != tt.beyondStarting {
						t.Errorf("installing %q, uninstalling %q, installed %v, beyond starting %v, want %+v",
							CurrentState.InstallingState, CurrentState.UninstallingState, installed, beyondStarting(), tt)
					}
				}
			})
		}
	}
}

var byHand *exec.Cmd

func take(t *testing.T, i int, step string) {
	t.Helper()
	log := filepath.Join(commands.COMMAND_BASE_DIR, "logs", "uninstall.log")
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	switch step {
	case "install starts":
		if err := commands.MarkFailedInstall(); err != nil {
			t.Fatal(err)
		}
		// Runs, and has the word among its arguments that tells it from others.
		cmd := exec.Command("sh", "-c", "sleep 60; true", commands.CLIName, "install")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		write(commands.INSTALLING_PID_FILE, strconv.Itoa(cmd.Process.Pid))
		CurrentState.InstallingState = InProgress
	case "install ends":
		// Whoever started the command says how it ended. Completed counts as
		// nothing here.
		CurrentState.InstallingState = ""
		if _, err := os.Stat(commands.INSTALL_LOCK); err != nil {
			CurrentState.InstallingState = Failed
		}
		if err := os.Remove(commands.INSTALLING_PID_FILE); err != nil {
			t.Fatal(err)
		}
	case "another version":
		commands.COMMAND_BASE_DIR = filepath.Join(filepath.Dir(commands.COMMAND_BASE_DIR), "v1.12.8")
	case "install by hand":
		script := filepath.Join(t.TempDir(), commands.CLIName)
		write(script, "sleep 60; true")
		cmd := exec.Command("sh", script, "install", "--version", "1.12.9")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		byHand = cmd
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		// The arguments are those of this program until the other one has started.
		for range 100 {
			if _, found := commands.InstallByHand(); found {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("not found")
	case "install by hand ends":
		_ = byHand.Process.Kill()
		_ = byHand.Wait()
	case "install fails":
		CurrentState.InstallingState = Failed
		CurrentState.InstallingProgress, CurrentState.InstallingProgressNum = "45%", 45
		if err := commands.MarkFailedInstall(); err != nil {
			t.Fatal(err)
		}
	case "install cut off":
		cmd := exec.Command("true")
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		write(commands.INSTALLING_PID_FILE, strconv.Itoa(cmd.Process.Pid))
	case "number reused":
		write(commands.INSTALLING_PID_FILE, strconv.Itoa(os.Getpid()))
	case "installed by hand":
		write(commands.INSTALL_LOCK, "1.12.9 k3s")
		write(k3sUnit, "")
	case "Kubernetes removed":
		if err := os.Remove(k3sUnit); err != nil {
			t.Fatal(err)
		}
	case "lock removed":
		if err := os.Remove(commands.INSTALL_LOCK); err != nil {
			t.Fatal(err)
		}
	case "removed by hand":
		// The length tells the runs apart on a file system with a coarse clock.
		write(log, "run "+strconv.Itoa(i)+strconv.Itoa(1<<(4*i))+"\n[Job] Uninstall Olares execute successfully!!! (2m3s)\n")
	case "removal by hand fails":
		write(log, "uninstall Olares failed: boom\n")
	case "removal fails":
		// As the uninstall command does: it stops the installation first.
		if err := os.Remove(commands.INSTALLING_PID_FILE); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := commands.MarkRemoval(); err != nil {
			t.Fatal(err)
		}
		write(log, "uninstall Olares failed: boom\n")
		CurrentState.UninstallingState = Failed
	default:
		t.Fatal(step)
	}
}

// Without a network the machine's own display is the only way to it.
func TestNoNetwork(t *testing.T) {
	removalForTest(t)
	CurrentState.InstallingState, CurrentState.UninstallingState = "", ""
	for name, allowed := range map[commands.Operations]bool{
		commands.ConnectWifi: true, commands.Reboot: true, commands.Shutdown: true, commands.ChangeHost: true,
		commands.Install: false, commands.Uninstall: false,
	} {
		if err := ValidateOp(NetworkNotReady, &commands.Operation{Name: name}); (err == nil) != allowed {
			t.Errorf("%s: %v", name, err)
		}
	}
	for install, removal := range map[ProcessingState]ProcessingState{Failed: "", "": Failed} {
		CurrentState.InstallingState, CurrentState.UninstallingState = install, removal
		if err := ValidateOp(NetworkNotReady, &commands.Operation{Name: commands.Uninstall}); err != nil {
			t.Errorf("clear away, installing %q, uninstalling %q: %v", install, removal, err)
		}
	}
}

// A daemon that started while the control plane was away knows a worker by how
// k3s is run on it.
func TestIsWorker(t *testing.T) {
	before := k3sUnit
	k3sUnit = filepath.Join(t.TempDir(), "k3s.service")
	t.Cleanup(func() { k3sUnit = before })
	for _, c := range []struct {
		role, unit string
		want       bool
	}{
		{"worker", "", true},
		{"master", "Environment=\"K3S_ROLE=agent\"\n", false},
		{"", "[Service]\nEnvironment=\"K3S_ROLE=agent\"\n", true},
		{"", "[Service]\nEnvironment=\"K3S_ROLE=server\"\n", false},
		{"", "# Environment=\"K3S_ROLE=agent\"\n", false},
		{"", "", false},
	} {
		_ = os.Remove(k3sUnit)
		if c.unit != "" {
			if err := os.WriteFile(k3sUnit, []byte(c.unit), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := IsWorker(&clistate.State{NodeRole: c.role}); got != c.want {
			t.Errorf("role %q, unit %q: %v", c.role, c.unit, got)
		}
	}
}

func TestStillInstalling(t *testing.T) {
	removalForTest(t)
	now := time.Now()
	done, long, activated := now.Add(-time.Minute), now.Add(-time.Hour), now.Unix()
	for _, c := range []struct {
		name      string
		finished  *time.Time
		activated *int64
		want      bool
	}{
		{"just installed", &done, nil, true},
		{"installed long ago", &long, nil, false},
		{"not installed by olaresd", nil, nil, false},
		{"activated at once", &done, &activated, false},
	} {
		CurrentState.InstallFinishedTime, CurrentState.InitializedTime = c.finished, c.activated
		if got := stillInstalling(now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
