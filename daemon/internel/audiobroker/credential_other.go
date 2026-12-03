//go:build !linux

package audiobroker

import "os/exec"

func configureAudioCommand(_ *exec.Cmd, _ Config) {}
