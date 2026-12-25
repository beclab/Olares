package storage

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/sys/mountinfo"
)

// CleanRootFSBackups removes only the local rollback directories created by
// BackupAndSwapRootFS. The migration marker must survive cleanup so a later
// enable-juicefs still recognizes the completed migration.
func CleanRootFSBackups(ctx context.Context, dryRun bool, out io.Writer, confirm func() error) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("rootfs backup cleanup is only supported on Linux")
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("root privileges required, run 'sudo olares-cli node clean-rootfs-backup'")
	}
	cleaner := rootFSBackupCleaner{
		mounts: func() ([]*mountinfo.Info, error) { return mountinfo.GetMounts(nil) },
		run: func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		},
	}
	return cleaner.clean(ctx, dryRun, out, confirm)
}

type rootFSBackupCleaner struct {
	mounts func() ([]*mountinfo.Info, error)
	run    func(context.Context, string, ...string) error
}

func isRootFSBackupName(name string) bool {
	base := filepath.Base(RootFSLocalBackupDir)
	if name == base {
		return true
	}
	// BackupAndSwapRootFS appends Unix seconds on a name collision.
	suffix, ok := strings.CutPrefix(name, base+".")
	if !ok || len(suffix) != 10 || suffix[0] == '0' {
		return false
	}
	_, err := strconv.ParseUint(suffix, 10, 64)
	return err == nil
}

func (c rootFSBackupCleaner) clean(ctx context.Context, dryRun bool, out io.Writer, confirm func() error) error {
	// /olares may itself be a symlink to /osdata/olares. Pin the parent
	// directory for the entire operation, including the confirmation prompt.
	dir, err := filepath.EvalSymlinks(OlaresRootDir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var backups []os.FileInfo
	for _, entry := range entries {
		if !isRootFSBackupName(entry.Name()) {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("refusing to remove %s: expected a directory, found %s", filepath.Join(dir, entry.Name()), info.Mode().Type())
		}
		backups = append(backups, info)
	}
	if len(backups) == 0 {
		_, err := fmt.Fprintln(out, "No local rootfs backups found, nothing to remove.")
		return err
	}
	if err := c.check(ctx, root, backups); err != nil {
		return err
	}
	for _, backup := range backups {
		if _, err := fmt.Fprintf(out, "Would remove %s\n", filepath.Join(dir, backup.Name())); err != nil {
			return err
		}
	}
	if dryRun {
		return nil
	}
	if confirm == nil {
		return fmt.Errorf("confirmation required to delete rootfs backups")
	}
	if err := confirm(); err != nil {
		return err
	}

	// The prompt and each recursive removal can take a long time. Recheck
	// the entire remaining set before touching the next directory.
	for i, backup := range backups {
		if err := c.check(ctx, root, backups[i:]); err != nil {
			return err
		}
		if err := root.RemoveAll(backup.Name()); err != nil {
			return fmt.Errorf("remove local rootfs backup %s: %w", backup.Name(), err)
		}
		if _, err := fmt.Fprintf(out, "Removed %s\n", filepath.Join(dir, backup.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (c rootFSBackupCleaner) check(ctx context.Context, root *os.Root, backups []os.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parent, err := root.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Stat(OlaresRootDir)
	if err != nil || !os.SameFile(parent, current) {
		return fmt.Errorf("%s changed during cleanup, retry the command", OlaresRootDir)
	}
	marker, err := root.Lstat(filepath.Base(MigrateStateFile))
	if err != nil || !marker.Mode().IsRegular() || !IsMigrationFinalized() {
		return fmt.Errorf("JuiceFS migration is not finalized, complete 'olares-cli node enable-juicefs' first")
	}
	if !IsJuiceFSEnabled() {
		return fmt.Errorf("JuiceFS is not enabled on this node")
	}
	// Check the mount before touching rootfs. Otherwise a missing mount
	// looks like a generic failure of "juicefs summary" on the local disk.
	if err := c.checkMounts(root.Name(), backups); err != nil {
		return err
	}
	if err := c.checkJuiceFS(ctx, root); err != nil {
		return err
	}
	// A bind mount may have appeared during the health probe.
	if err := c.checkMounts(root.Name(), backups); err != nil {
		return err
	}
	for _, backup := range backups {
		info, err := root.Lstat(backup.Name())
		if err != nil || !os.SameFile(backup, info) {
			return fmt.Errorf("backup %s changed during cleanup, retry the command", backup.Name())
		}
	}
	return ctx.Err()
}

func (c rootFSBackupCleaner) checkJuiceFS(ctx context.Context, root *os.Root) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := c.run(ctx, "systemctl", "is-active", "--quiet", "etcd.service"); err != nil {
		return fmt.Errorf("run this command on the active Olares master (etcd.service check failed): %w", err)
	}
	if err := c.run(ctx, "systemctl", "is-active", "--quiet", "juicefs.service"); err != nil {
		return fmt.Errorf("juicefs.service is not active: %w", err)
	}
	if err := c.run(ctx, "systemctl", "is-enabled", "--quiet", "juicefs.service"); err != nil {
		return fmt.Errorf("juicefs.service is not enabled at boot: %w", err)
	}
	name := filepath.Base(OlaresJuiceFSRootDir)
	info, err := root.Lstat(name)
	if err != nil {
		return fmt.Errorf("inspect rootfs: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a rootfs directory at %s", OlaresJuiceFSRootDir)
	}
	rootfs := filepath.Join(root.Name(), name)
	if err := c.run(ctx, JuiceFsFile, "summary", rootfs); err != nil {
		return fmt.Errorf("JuiceFS health check failed at %s: %w", rootfs, err)
	}
	entries, err := fs.ReadDir(root.FS(), name)
	if err != nil {
		return fmt.Errorf("read JuiceFS rootfs: %w", err)
	}
	// An empty JuiceFS volume can still expose its internal control files.
	if !slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return !strings.HasPrefix(entry.Name(), ".") }) {
		return fmt.Errorf("refusing to delete backups: JuiceFS rootfs %s appears empty", rootfs)
	}
	return ctx.Err()
}

func (c rootFSBackupCleaner) checkMounts(dir string, backups []os.FileInfo) error {
	mounts, err := c.mounts()
	if err != nil {
		return fmt.Errorf("read mount table: %w", err)
	}
	rootfs := filepath.Join(dir, filepath.Base(OlaresJuiceFSRootDir))
	temp := filepath.Join(dir, filepath.Base(MigrationTempMountPoint))
	var parent *mountinfo.Info
	mounted := false
	for _, m := range mounts {
		switch m.Mountpoint {
		case rootfs:
			if mounted || m.FSType != juiceFSMountType || m.Root != "/" {
				return fmt.Errorf("unexpected mount at %s, expected a single JuiceFS root", rootfs)
			}
			mounted = true
		case temp:
			return fmt.Errorf("migration mount %s is still active", temp)
		}
		if atOrBelow(dir, m.Mountpoint) && (parent == nil || len(m.Mountpoint) > len(parent.Mountpoint)) {
			parent = m
		}
	}
	if !mounted {
		return fmt.Errorf("JuiceFS is not mounted at %s", rootfs)
	}
	if parent == nil {
		return fmt.Errorf("cannot identify the filesystem containing %s", dir)
	}

	// A bind mount elsewhere can still serve the old rootfs. Its mountinfo
	// root is relative to the backing filesystem, which may be /osdata.
	base := filepath.Join(parent.Root, strings.TrimPrefix(dir, parent.Mountpoint))
	for _, backup := range backups {
		path := filepath.Join(dir, backup.Name())
		source := filepath.Join(base, backup.Name())
		for _, m := range mounts {
			if atOrBelow(m.Mountpoint, path) {
				return fmt.Errorf("refusing to delete %s: found mount at %s", path, m.Mountpoint)
			}
			if m.Major == parent.Major && m.Minor == parent.Minor && atOrBelow(m.Root, source) {
				return fmt.Errorf("refusing to delete %s: backup data is mounted at %s", path, m.Mountpoint)
			}
		}
	}
	return nil
}

func atOrBelow(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}
