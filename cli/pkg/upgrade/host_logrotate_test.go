package upgrade

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/require"
)

func TestHostLogrotateStages(t *testing.T) {
	for _, v := range []string{"1.12.9-20261222", "1.12.9"} {
		plan, err := BuildPlan(semver.MustParse(v))
		require.NoError(t, err)
		i, ok := taskIndex(plan, "ConfigureHostLogrotate")
		require.True(t, ok, v)
		require.Equal(t, PlacementAllNodes, plan.Stages[i].Placement)
	}
}

func TestHostLogrotateConfig(t *testing.T) {
	paths := []string{"/var/log/messages", "/var/log/dmesg.log", "/var/log/maillog", "/var/log/cron", "/var/log/boot.log", "/var/log/secure", "/var/log/spooler"}
	config := hostLogrotateConfig(nil)
	require.Equal(t, append(paths, "{", "daily", "rotate", "7", "compress", "missingok", "notifempty", "copytruncate", "}"), strings.Fields(config))
	covered := map[string]bool{paths[0]: true}
	require.Equal(t, strings.TrimPrefix(config, paths[0]+"\n"), hostLogrotateConfig(covered))
	for _, p := range paths {
		covered[p] = true
	}
	require.Empty(t, hostLogrotateConfig(covered))
}

func TestHostLogrotateMissingBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	require.NoError(t, new(configureHostLogrotate).Execute(nil))
}

func TestHostLogrotateInstall(t *testing.T) {
	bin, err := exec.LookPath("logrotate")
	if err != nil || os.Geteuid() != 0 {
		t.Skip("requires logrotate and root ownership")
	}
	dir := t.TempDir()
	rules := filepath.Join(dir, "logrotate.d")
	require.NoError(t, os.Mkdir(rules, 0755))
	conf := filepath.Join(dir, "logrotate.conf")
	path := filepath.Join(rules, "olares-host-logs")
	system := filepath.Join(rules, "system")
	require.NoError(t, os.WriteFile(conf, []byte("include "+rules+"\n"), 0644))
	install := func() error { return installHostLogrotate(bin, conf, path) }
	check := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, want, string(got))
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0644), info.Mode().Perm())
	}
	require.NoError(t, install())
	check(hostLogrotateConfig(nil))
	existing := "/var/log/messages\n/var/log/spool* {\n weekly\n missingok\n}\n"
	require.NoError(t, os.WriteFile(system, []byte(existing), 0644))
	want := hostLogrotateConfig(map[string]bool{"/var/log/messages": true, "/var/log/spooler": true})
	for i := 0; i < 2; i++ {
		require.NoError(t, install())
		check(want)
		got, err := os.ReadFile(system)
		require.NoError(t, err)
		require.Equal(t, existing, string(got))
	}
	// The new file is ignored when the main config omits the include.
	require.NoError(t, os.WriteFile(conf, []byte("weekly\n"), 0644))
	require.ErrorContains(t, install(), "did not load")
	check(want)
	require.NoError(t, os.WriteFile(conf, []byte("include "+rules+"\n"), 0644))
	require.NoError(t, os.WriteFile(system, []byte(hostLogrotateConfig(nil)), 0644))
	require.NoError(t, install())
	require.NoFileExists(t, path)
	entries, err := os.ReadDir(rules)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

// Exercise real rotations exclusively under a temporary directory.
func TestHostLogrotateRetention(t *testing.T) {
	bin, err := exec.LookPath("logrotate")
	if err != nil {
		t.Skip("requires logrotate")
	}
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	config := filepath.Join(dir, "rules")
	state := filepath.Join(dir, "state")
	log := filepath.Join(dir, "messages")
	rules := strings.ReplaceAll(hostLogrotateConfig(nil), "/var/log/", dir+"/")
	require.NoError(t, os.WriteFile(config, []byte(rules), 0644))
	empty := filepath.Join(dir, "secure")
	require.NoError(t, os.WriteFile(empty, nil, 0600))
	for _, value := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
		require.NoError(t, os.WriteFile(log, []byte(value), 0600))
		before, err := os.Stat(log)
		require.NoError(t, err)
		out, err := exec.Command(bin, "-f", "-s", state, config).CombinedOutput()
		require.NoError(t, err, string(out))
		after, err := os.Stat(log)
		require.NoError(t, err)
		require.True(t, os.SameFile(before, after))
		require.Zero(t, after.Size())
	}
	require.NoFileExists(t, empty+".1.gz")
	archives, err := filepath.Glob(log + ".*.gz")
	require.NoError(t, err)
	require.Len(t, archives, 7)
	for i, want := range []string{"eight", "seven", "six", "five", "four", "three", "two"} {
		got, err := exec.Command("gzip", "-dc", archives[i]).Output()
		require.NoError(t, err)
		require.Equal(t, want, string(got))
	}
}
