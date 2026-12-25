package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moby/sys/mountinfo"
	"github.com/stretchr/testify/require"
)

const timestampedBackup = "rootfs.local.bak.1798041600"

type backupFixture struct {
	rootFSBackupCleaner
	dir     string
	mounted []*mountinfo.Info
	failCmd string
}

func newBackupFixture(t *testing.T) *backupFixture {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	f := &backupFixture{dir: filepath.Join(tmp, "data", "olares")}
	oldDir, oldMarker, oldUnit := OlaresRootDir, MigrateStateFile, JuiceFsServiceFile
	t.Cleanup(func() {
		OlaresRootDir, MigrateStateFile, JuiceFsServiceFile = oldDir, oldMarker, oldUnit
	})
	OlaresRootDir = filepath.Join(tmp, "olares")
	MigrateStateFile = filepath.Join(OlaresRootDir, ".jfs-migrate.state")
	JuiceFsServiceFile = filepath.Join(tmp, "juicefs.service")
	require.NoError(t, os.MkdirAll(f.dir, 0o755))
	require.NoError(t, os.Symlink(f.dir, OlaresRootDir))
	require.NoError(t, os.WriteFile(MigrateStateFile, []byte("finalized"), 0o644))
	require.NoError(t, os.WriteFile(JuiceFsServiceFile, nil, 0o644))
	for _, name := range []string{"rootfs", "rootfs.local.bak", timestampedBackup} {
		require.NoError(t, os.MkdirAll(filepath.Join(f.dir, name, "user"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, name, "user", "file"), []byte("data"), 0o644))
	}
	f.mounted = []*mountinfo.Info{
		{Mountpoint: filepath.Join(f.dir, "rootfs"), FSType: juiceFSMountType, Root: "/"},
		{Mountpoint: "/", Root: "/", Major: 8, Minor: 1},
		{Mountpoint: filepath.Dir(f.dir), Root: "/", Major: 8, Minor: 2},
	}
	f.mounts = func() ([]*mountinfo.Info, error) { return f.mounted, nil }
	f.run = func(_ context.Context, name string, args ...string) error {
		if name+" "+strings.Join(args, " ") == f.failCmd {
			return errors.New("probe failed")
		}
		return nil
	}
	return f
}

func TestCleanRootFSBackups(t *testing.T) {
	f := newBackupFixture(t)
	keep := []string{"rootfs.local.bak.old", "rootfs.local.bak.123", "rootfs.local.bak.123456789x",
		"rootfs.local.bak.1798041600.extra", ".rootfs-jfs-migrate", "data"}
	for _, name := range keep {
		require.NoError(t, os.Mkdir(filepath.Join(f.dir, name), 0o755))
	}
	live := filepath.Join(f.dir, "rootfs", "user", "file")
	require.NoError(t, os.Symlink(live, filepath.Join(f.dir, "rootfs.local.bak", "link")))
	f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: filepath.Join(f.dir, "rootfs.local.bak.old")})
	// A matching bind source on a different filesystem is unrelated.
	f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: "/mnt/elsewhere", Root: "/olares/rootfs.local.bak", Major: 8, Minor: 1})

	unexpected := func() error { t.Fatal("unexpected confirmation"); return nil }
	var out bytes.Buffer
	require.NoError(t, f.clean(t.Context(), true, &out, unexpected))
	require.Equal(t, "Would remove "+filepath.Join(f.dir, "rootfs.local.bak")+"\nWould remove "+filepath.Join(f.dir, timestampedBackup)+"\n", out.String())

	declined := errors.New("cancel")
	require.ErrorIs(t, f.clean(t.Context(), false, io.Discard, func() error { return declined }), declined)
	for _, name := range []string{"rootfs.local.bak", timestampedBackup} {
		require.FileExists(t, filepath.Join(f.dir, name, "user", "file"))
	}

	out.Reset()
	require.NoError(t, f.clean(t.Context(), false, &out, func() error { return nil }))
	for _, name := range []string{"rootfs.local.bak", timestampedBackup} {
		require.NoDirExists(t, filepath.Join(f.dir, name))
		require.Contains(t, out.String(), "Removed "+filepath.Join(f.dir, name))
	}
	for _, name := range keep {
		require.DirExists(t, filepath.Join(f.dir, name))
	}
	require.FileExists(t, live)
	require.True(t, IsMigrationFinalized())
	require.True(t, IsJuiceFSEnabled())
	require.NoError(t, f.clean(t.Context(), false, io.Discard, unexpected))
}

func TestCleanRootFSBackupsRefusesUnsafeState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *backupFixture)
		want   string
	}{
		{"interrupted", func(t *testing.T, f *backupFixture) {
			require.NoError(t, os.WriteFile(MigrateStateFile, []byte("enabled"), 0o644))
		}, "not finalized"},
		{"missing marker", func(t *testing.T, f *backupFixture) {
			require.NoError(t, os.Remove(MigrateStateFile))
		}, "not finalized"},
		{"symlink marker", func(t *testing.T, f *backupFixture) {
			require.NoError(t, os.Rename(MigrateStateFile, MigrateStateFile+".saved"))
			require.NoError(t, os.Symlink(MigrateStateFile+".saved", MigrateStateFile))
		}, "not finalized"},
		{"missing unit", func(t *testing.T, f *backupFixture) {
			require.NoError(t, os.Remove(JuiceFsServiceFile))
		}, "not enabled"},
		{"worker", func(t *testing.T, f *backupFixture) {
			f.failCmd = "systemctl is-active --quiet etcd.service"
		}, "master"},
		{"dead service", func(t *testing.T, f *backupFixture) {
			f.failCmd = "systemctl is-active --quiet juicefs.service"
		}, "not active"},
		{"disabled service", func(t *testing.T, f *backupFixture) {
			f.failCmd = "systemctl is-enabled --quiet juicefs.service"
		}, "not enabled at boot"},
		{"disconnected FUSE", func(t *testing.T, f *backupFixture) {
			f.failCmd = JuiceFsFile + " summary " + filepath.Join(f.dir, "rootfs")
		}, "health check failed"},
		{"empty JuiceFS", func(t *testing.T, f *backupFixture) {
			require.NoError(t, os.RemoveAll(filepath.Join(f.dir, "rootfs", "user")))
			require.NoError(t, os.Mkdir(filepath.Join(f.dir, "rootfs", ".trash"), 0o755))
		}, "appears empty"},
		{"mount table error", func(t *testing.T, f *backupFixture) {
			f.mounts = func() ([]*mountinfo.Info, error) { return nil, os.ErrPermission }
		}, "mount table"},
		{"not mounted", func(t *testing.T, f *backupFixture) {
			f.mounted = nil
			f.failCmd = JuiceFsFile + " summary " + filepath.Join(f.dir, "rootfs")
		}, "not mounted"},
		{"wrong filesystem", func(t *testing.T, f *backupFixture) {
			f.mounted[0].FSType = "ext4"
		}, "unexpected mount"},
		{"overmounted rootfs", func(t *testing.T, f *backupFixture) {
			f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: filepath.Join(f.dir, "rootfs"), FSType: "tmpfs"})
		}, "unexpected mount"},
		{"temporary mount", func(t *testing.T, f *backupFixture) {
			f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: filepath.Join(f.dir, ".rootfs-jfs-migrate")})
		}, "migration mount"},
		{"backup mounted", func(t *testing.T, f *backupFixture) {
			f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: filepath.Join(f.dir, timestampedBackup)})
		}, "found mount"},
		{"nested bind mount", func(t *testing.T, f *backupFixture) {
			f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: filepath.Join(f.dir, timestampedBackup, "user")})
		}, "found mount"},
		{"mount during health probe", func(t *testing.T, f *backupFixture) {
			f.run = func(_ context.Context, name string, args ...string) error {
				if name == JuiceFsFile {
					f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: filepath.Join(f.dir, timestampedBackup, "user")})
				}
				return nil
			}
		}, "found mount"},
		{"bind source", func(t *testing.T, f *backupFixture) {
			f.mounted = append(f.mounted, &mountinfo.Info{
				Mountpoint: "/var/lib/kubelet/pods/volume", Root: "/olares/" + timestampedBackup + "/user", Major: 8, Minor: 2,
			})
		}, "backup data is mounted"},
		{"symlink", func(t *testing.T, f *backupFixture) {
			require.NoError(t, os.Symlink("rootfs", filepath.Join(f.dir, "rootfs.local.bak.1798041601")))
		}, "expected a directory"},
		{"file", func(t *testing.T, f *backupFixture) {
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, "rootfs.local.bak.1798041601"), nil, 0o644))
		}, "expected a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBackupFixture(t)
			tc.change(t, f)
			err := f.clean(t.Context(), false, io.Discard, func() error {
				t.Fatal("asked for confirmation before validating every backup")
				return nil
			})
			require.ErrorContains(t, err, tc.want)
			for _, name := range []string{"rootfs.local.bak", timestampedBackup} {
				require.FileExists(t, filepath.Join(f.dir, name, "user", "file"))
			}
		})
	}
}

func TestCleanRootFSBackupsRechecksAfterConfirmation(t *testing.T) {
	f := newBackupFixture(t)
	path := filepath.Join(f.dir, timestampedBackup)
	err := f.clean(t.Context(), false, io.Discard, func() error {
		require.NoError(t, os.Rename(path, path+".saved"))
		return os.Mkdir(path, 0o755)
	})
	require.ErrorContains(t, err, "changed")
	require.DirExists(t, path)
	require.FileExists(t, filepath.Join(f.dir, "rootfs.local.bak", "user", "file"))
}

func TestCleanRootFSBackupsRechecksMountsAfterConfirmation(t *testing.T) {
	f := newBackupFixture(t)
	err := f.clean(t.Context(), false, io.Discard, func() error {
		f.mounted = append(f.mounted, &mountinfo.Info{Mountpoint: filepath.Join(f.dir, timestampedBackup, "user")})
		return nil
	})
	require.ErrorContains(t, err, "found mount")
	for _, name := range []string{"rootfs.local.bak", timestampedBackup} {
		require.FileExists(t, filepath.Join(f.dir, name, "user", "file"))
	}
}
