package commands

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
// mark holds which removals were done by then, see RemovedSinceMark.
func MarkFailedInstall() error {
	return os.WriteFile(INSTALL_FAILED_MARK, []byte(strings.Join(removals(), "\n")), 0o600)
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
	known := strings.Split(string(before), "\n")
	return slices.ContainsFunc(removals(), func(removal string) bool { return !slices.Contains(known, removal) })
}

// removals tells one completed removal from another, by the log it left. Every
// version of Olares has its own, and the one that was removed need not be the
// one that olaresd came with. The clock is not to be relied on for more: a
// machine without a network may have it wrong.
func removals() []string {
	logs, _ := filepath.Glob(filepath.Join(filepath.Dir(COMMAND_BASE_DIR), "*", "logs", "uninstall.log"))
	var done []string
	for _, log := range logs {
		if run := completed(log); run != "" {
			done = append(done, run)
		}
	}
	return done
}

// completed is empty when the run that log is about did not get to its end.
func completed(log string) string {
	f, err := os.Open(log)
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
	return fmt.Sprintf("%s %d %d", filepath.Base(filepath.Dir(filepath.Dir(log))), info.ModTime().UnixNano(), info.Size())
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
