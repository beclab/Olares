package uninstall

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/beclab/Olares/daemon/pkg/cli"
	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/commands"
	"github.com/nxadm/tail"
	"k8s.io/klog/v2"
)

type uninstall struct {
	commands.Operation
	attempt int64
	// ended gets the channel on which the command says how it ended.
	ended chan (<-chan error)
}

var _ commands.Interface = &uninstall{}

func New() commands.Interface {
	return &uninstall{
		Operation: commands.Operation{
			Name: commands.Uninstall,
		},
	}
}

func (i *uninstall) Execute(ctx context.Context, p any) (res any, err error) {
	// The state is not looked at between the end of the one command and the
	// start of the other, which would read as a failed installation.
	state.TerminusStateMu.Lock()
	err = i.start(ctx)
	state.TerminusStateMu.Unlock()
	if err != nil {
		return nil, err
	}

	state.ChangeTerminusStateTo(state.Uninstalling)
	state.CurrentState.UninstallingState = state.InProgress
	state.CurrentState.UninstallingProgress = "1%"
	state.CurrentState.UninstallingProgressNum = 1

	return nil, nil

}

// attempt counts the runs, so that one that was stopped for the next does not
// report how it ended.
var attempt atomic.Int64

func (i *uninstall) start(ctx context.Context) error {
	if _, found := commands.InstallByHand(); found {
		// It began after the state was last looked at.
		return errors.New("olares is being installed")
	}
	i.attempt = attempt.Add(1)
	i.ended = make(chan (<-chan error), 1)
	for pidFile, command := range map[string]string{commands.INSTALLING_PID_FILE: "install", commands.UNINSTALLING_PID_FILE: "uninstall"} {
		if err := commands.StopCLI(pidFile, command, 5*time.Second); err != nil {
			return err
		}
	}

	marked := commands.RemovalMarked()
	if err := commands.MarkRemoval(); err != nil {
		klog.Error("remember the removal, ", err)
	}

	cmd := commands.NewBaseCommand()
	cmd.WithDir_(commands.COMMAND_BASE_DIR).
		WithPid_(commands.UNINSTALLING_PID_FILE).
		AddEnv_("PREPARED", "1").
		WithWatchDog_(i.watch)

	result, err := cmd.RunAsyncWithResult_(ctx, "sudo", cli.TERMINUS_CLI, "uninstall", "--phase", "install", "--base-dir", commands.TERMINUS_BASE_DIR)
	if err != nil {
		if !marked {
			commands.ClearRemovalMark()
		}
		return err
	}
	i.ended <- result
	return nil
}

func (i *uninstall) watch(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		finish := func() {
			// Only the command knows whether it got to its end: a machine that
			// was never installed to the end has no INSTALL_LOCK to go by.
			err := <-<-i.ended
			if errors.Is(err, exec.ErrWaitDelay) {
				// It succeeded, and left something running that keeps its output.
				err = nil
			}
			if i.attempt != attempt.Load() {
				return
			}
			installed, lockErr := state.IsTerminusInstalled()
			if err = errors.Join(err, lockErr); err != nil || installed {
				klog.Error("olares is not removed, ", err)
				state.CurrentState.UninstallingState = state.Failed
				return
			}
			state.Removed()
		}

		for {
			select {
			case <-ctx.Done():
				finish()
				return
			case <-ticker.C:
				i.tailLog()
			}
		}
	}()
}

func (i *uninstall) tailLog() {
	tailFile := commands.COMMAND_BASE_DIR + "/logs/uninstall.log"

	info, err := os.Stat(tailFile)
	if err != nil {
		klog.Error(err)
		return
	}

	filesize := info.Size()
	tailsize := min(filesize, 512)

	t, err := tail.TailFile(tailFile,
		tail.Config{Follow: false, Location: &tail.SeekInfo{Offset: -tailsize, Whence: io.SeekEnd}})
	if err != nil {
		klog.Error("tail log error, ", err)
		return
	}

	for line := range t.Lines {
		for _, p := range ProgressWords {
			if strings.Contains(line.Text, p.KeyWords) {
				if state.CurrentState.UninstallingProgressNum < p.ProgressNum {
					state.CurrentState.UninstallingProgress = p.Progress
					state.CurrentState.UninstallingProgressNum = p.ProgressNum
					state.CurrentState.UninstallingState = state.InProgress
				}
			}
		}
	}
}

type Progress struct {
	KeyWords    string
	Progress    string
	ProgressNum int
}

var (
	ProgressWords = []Progress{
		{"Uninstalling OS ...", "1%", 1},
		{"remove kubernetes cluster", "2%", 2},
		{"[Module] GetStorage", "5%", 5},
		{"[Module] DeleteClusterModule", "15%", 15},
		{"[Module] ClearOSModule", "35%", 35},
		{"[Module] UninstallAutoRenewCertsModule", "50%", 50},
		{"[Module] KillContainerdProcess", "60%", 60},
		{"[Module] DeleteUserData", "80%", 80},
		{"[Module] DeletePhaseFlag", "95%", 95},
	}
)
