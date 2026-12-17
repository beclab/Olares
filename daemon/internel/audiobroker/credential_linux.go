//go:build linux

package audiobroker

import (
	"os"
	"os/exec"
	"syscall"
)

func configureAudioCommand(command *exec.Cmd, cfg Config) {
	if os.Geteuid() != 0 {
		return
	}
	command.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{
		Uid: cfg.HostUID, Gid: cfg.HostGID, Groups: append([]uint32(nil), cfg.HostGroups...),
	}}
}
