//go:build !unix

package upgrade

import (
	"errors"
	"os"
)

// The local kubeadm config migration runs only on Unix nodes.
func preserveKubeadmFileOwner(_ *os.File, _ os.FileInfo) error {
	return errors.ErrUnsupported
}
