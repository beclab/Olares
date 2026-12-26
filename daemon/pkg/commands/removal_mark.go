package commands

import (
	"bytes"
	"errors"
	"fmt"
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
// or for an Olares that broke, and nothing would offer to clear it away. It is
// written when an installation starts, because one that loses its power or is
// stopped cannot do it at the end, and means nothing while that goes on. The
// mark holds which removal was the last one by then, see RemovedSinceMark.
func MarkFailedInstall() error {
	return os.WriteFile(INSTALL_FAILED_MARK, []byte(lastRemoval()), 0o600)
}

func FailedInstallMarked() bool {
	_, err := os.Stat(INSTALL_FAILED_MARK)
	return err == nil
}

// RemovedSinceMark says whether a removal got to its end after
// MarkFailedInstall. One that somebody ran by hand leaves the mark, and says so
// in its log only.
func RemovedSinceMark() bool {
	before, err := os.ReadFile(INSTALL_FAILED_MARK)
	if err != nil {
		return false
	}
	last := lastRemoval()
	return last != "" && last != string(before)
}

// lastRemoval tells one completed removal from another, and is empty when the
// last one did not get to its end. The clock is not to be relied on for more: a
// machine without a network may have it wrong.
func lastRemoval() string {
	f, err := os.Open(uninstallLog())
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	end := make([]byte, min(info.Size(), 4096))
	if _, err := f.ReadAt(end, info.Size()-int64(len(end))); err != nil || !bytes.Contains(end, []byte("Uninstall Olares execute successfully")) {
		return ""
	}
	return fmt.Sprintf("%d %d", info.ModTime().UnixNano(), info.Size())
}

func uninstallLog() string {
	return filepath.Join(COMMAND_BASE_DIR, "logs", "uninstall.log")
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
