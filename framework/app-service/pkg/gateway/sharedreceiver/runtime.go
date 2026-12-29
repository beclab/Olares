package sharedreceiver

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Envoy and the proof loop share one lifecycle and one Kubernetes container ID.
// Neither an orphaned listener nor an orphaned reporter can remain ready.
func RunReceiver(ctx context.Context) error {
	return runReceiver(ctx, mount, streamSocket)
}

func runReceiver(ctx context.Context, dir, socket string) error {
	return supervise(ctx, dir, socket, observeLoop, "/usr/local/bin/envoy", envoyArgs(dir+"/bootstrap.json")...)
}
func supervise(ctx context.Context, dir, socket string, observe func(context.Context, func(time.Time)) error, binary string, args ...string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 4 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	active := &streams{path: dir + "/listener.json", live: make(map[*stream]struct{})}
	done := make(chan error, 2)
	go func() { done <- active.serve(ctx, socket); cancel() }()
	go func() { done <- observe(ctx, active.confirm); cancel() }()
	err := cmd.Wait()
	cancel()
	return errors.Join(err, <-done, <-done)
}
