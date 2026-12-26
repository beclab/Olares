package commands

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStopCLI(t *testing.T) {
	for name, trap := range map[string]string{"ends when asked": "", "has to be killed": "trap '' TERM; "} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			script, child, pidFile := filepath.Join(dir, "olares-cli"), filepath.Join(dir, "child"), filepath.Join(dir, "installing.pid")
			body := "#!/bin/sh\n" + trap + "sh -c '" + strings.ReplaceAll(trap, "'", `'\\''`) + "echo $$ > " + child + "; sleep 60; sleep 60' &\nwait\nwait\n"
			if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			cmd := NewBaseCommand().WithPid_(pidFile).WithWatchDog_(func(ctx context.Context) { go func() { <-ctx.Done(); close(ended) }() })
			if err := cmd.RunAsync_(context.Background(), script, "install"); err != nil {
				t.Fatal(err)
			}
			var pid int
			for range 100 {
				raw, _ := os.ReadFile(child)
				if pid, _ = strconv.Atoi(strings.TrimSpace(string(raw))); pid != 0 {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if pid == 0 {
				t.Fatal("the child did not start")
			}
			if _, ok := RunningCLI(pidFile, "uninstall"); ok {
				t.Error("taken for another command")
			}
			if _, ok := RunningCLI(pidFile, "install"); !ok {
				t.Error("not found")
			}
			if err := StopCLI(pidFile, "install", 300*time.Millisecond); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && !strings.Contains(string(raw), ") Z ") {
				t.Errorf("the child goes on: %s", raw)
			} else if err != nil && syscall.Kill(pid, 0) == nil {
				t.Error("the child goes on")
			}
			if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
				t.Errorf("the pid file is left: %v", err)
			}
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Error("whoever started it was not told")
			}
		})
	}
}

// After a restart of the machine the number belongs to something else.
func TestStopCLILeavesOthersAlone(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "installing.pid")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StopCLI(pidFile, "install", time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Errorf("the pid file is left: %v", err)
	}

	for args, want := range map[string]bool{
		"/usr/local/bin/olares-cli install --version 1": true,
		"sudo /usr/local/bin/olares-cli install":        true,
		"apt install olares-cli":                        false,
		"apt install curl":                              false,
		"olares-cli uninstall --phase install":          false,
		"olares-cli":                                    false,
	} {
		if got := isCLI(strings.Fields(args), "install"); got != want {
			t.Errorf("%s: %v", args, got)
		}
	}
}
