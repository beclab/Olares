package commands

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// RunningCLI returns the process that pidFile names, if it still is the
// olares-cli command it was written for. The file outlives a restart of the
// machine, after which the number may belong to anything.
func RunningCLI(pidFile, command string) (*process.Process, bool) {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return nil, false
	}
	pid, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 32)
	if err != nil || pid <= 1 {
		return nil, false
	}
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		return nil, false
	}
	args, err := p.CmdlineSlice()
	if err != nil || !isCLI(args, command) || !alive(p) {
		return nil, false
	}
	return p, true
}

// CLIName is what olares-cli is called among the processes.
var CLIName = "olares-cli"

// isCLI says whether args run the given olares-cli command, also through sudo.
// The command alone is not enough: apt has an install as well.
func isCLI(args []string, command string) bool {
	for i, arg := range args {
		if filepath.Base(arg) == CLIName && i+1 < len(args) && args[i+1] == command {
			return true
		}
	}
	return false
}

// InstallByHand finds an installation that olaresd did not start, and so has no
// pid file.
func InstallByHand() (pid int32, found bool) {
	if _, ours := RunningCLI(INSTALLING_PID_FILE, "install"); ours {
		return 0, false
	}
	all, err := process.Processes()
	if err != nil {
		return 0, false
	}
	for _, p := range all {
		args, err := p.CmdlineSlice()
		if err != nil {
			continue
		}
		// A script has its interpreter in front, and sudo is not the command.
		for i, arg := range args[:max(len(args)-1, 0)] {
			if i < 2 && filepath.Base(arg) == CLIName && args[i+1] == "install" && filepath.Base(args[0]) != "sudo" && alive(p) {
				return p.Pid, true
			}
		}
	}
	return 0, false
}

// StopCLI ends the olares-cli command that pidFile names, with everything it
// started, and leaves no pidFile behind. It returns an error if something is
// still running: the caller must not start what would get in its way.
func StopCLI(pidFile, command string, grace time.Duration) error {
	if p, ok := RunningCLI(pidFile, command); ok {
		left := []*process.Process{p}
		stop := func(sig syscall.Signal) bool {
			for deadline := time.Now().Add(grace); ; time.Sleep(50 * time.Millisecond) {
				// Children first: they lose their parent when it goes.
				for i := 0; i < len(left); i++ {
					children, _ := left[i].Children()
					for _, child := range children {
						if !slices.ContainsFunc(left, func(p *process.Process) bool { return p.Pid == child.Pid }) {
							left = append(left, child)
						}
					}
				}
				left = slices.DeleteFunc(left, func(p *process.Process) bool { return !alive(p) })
				if len(left) == 0 {
					return true
				}
				if time.Now().After(deadline) {
					return false
				}
				for _, p := range left {
					_ = p.SendSignal(sig)
				}
			}
		}
		if !stop(syscall.SIGTERM) && !stop(syscall.SIGKILL) {
			return fmt.Errorf("olares-cli %s does not stop", command)
		}
	}
	// Whoever started the command removes the file as well, and must not get to
	// do that once a new one is in its place.
	for range 40 {
		if _, err := os.Stat(pidFile); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := os.Remove(pidFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func alive(p *process.Process) bool {
	// This also tells it from a later process with the same number.
	if running, err := p.IsRunning(); err != nil || !running {
		return false
	}
	status, err := p.Status()
	return err != nil || !slices.Contains(status, process.Zombie)
}
