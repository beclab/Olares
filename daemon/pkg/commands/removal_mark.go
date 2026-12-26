package commands

import (
	"errors"
	"os"
	"path/filepath"

	"k8s.io/klog/v2"
)

// REMOVAL_MARK exists from the start of a removal until Olares is gone or runs
// again. It is what remains of one that failed or lost its power, once olaresd
// has restarted. Only root writes there: the machine's display takes it as
// leave to go on removing without a signature.
var REMOVAL_MARK = "/var/lib/olares/uninstalling"

// MarkRemoval puts the mark on disk before anything is removed.
func MarkRemoval() error {
	if err := os.MkdirAll(filepath.Dir(REMOVAL_MARK), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(REMOVAL_MARK, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func RemovalMarked() bool {
	_, err := os.Stat(REMOVAL_MARK)
	return err == nil
}

// MarkFailedInstall remembers that what is on this machine is part of an
// installation. Without INSTALL_LOCK it would otherwise pass for none at all,
// or for an Olares that broke, and nothing would offer to clear it away. It
// goes with the rest of the base directory when that is removed.
func MarkFailedInstall() error {
	return os.WriteFile(INSTALL_FAILED_MARK, nil, 0o600)
}

func FailedInstallMarked() bool {
	_, err := os.Stat(INSTALL_FAILED_MARK)
	return err == nil
}

func ClearFailedInstallMark() {
	if err := os.Remove(INSTALL_FAILED_MARK); err != nil && !errors.Is(err, os.ErrNotExist) {
		klog.Error("forget the failed installation, ", err)
	}
}

func ClearRemovalMark() {
	if err := os.Remove(REMOVAL_MARK); err != nil && !errors.Is(err, os.ErrNotExist) {
		klog.Error("forget the removal, ", err)
	}
}
