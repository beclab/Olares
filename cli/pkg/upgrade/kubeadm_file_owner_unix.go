//go:build unix

package upgrade

import (
	"fmt"
	"os"
	"syscall"
)

// Preserve the original owner before atomically replacing the kubeadm config.
func preserveKubeadmFileOwner(file *os.File, original os.FileInfo) error {
	stat, ok := original.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("missing ownership information for %s", original.Name())
	}
	return file.Chown(int(stat.Uid), int(stat.Gid))
}
