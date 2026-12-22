package upgrade

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/logger"
	"github.com/beclab/Olares/cli/pkg/core/task"
)

type upgrader_1_12_9_20261222 struct{ breakingUpgraderBase }

func (upgrader_1_12_9_20261222) Version() *semver.Version {
	return semver.MustParse("1.12.9-20261222")
}

func (u upgrader_1_12_9_20261222) PostUpgradeNode() []task.Interface {
	return append([]task.Interface{hostLogrotateTask()}, u.upgraderBase.PostUpgradeNode()...)
}

func init() {
	registerDailyUpgrader(upgrader_1_12_9_20261222{})
}

func hostLogrotateTask() task.Interface {
	return &task.LocalTask{Name: "ConfigureHostLogrotate", Action: new(configureHostLogrotate)}
}

type configureHostLogrotate struct{ common.KubeAction }

func (*configureHostLogrotate) Execute(_ connector.Runtime) error {
	bin, err := exec.LookPath("logrotate")
	if errors.Is(err, exec.ErrNotFound) {
		logger.Warnf("logrotate is not installed, skipping host log rotation configuration")
		return nil
	}
	if err != nil {
		return err
	}
	return installHostLogrotate(bin, "/etc/logrotate.conf", "/etc/logrotate.d/olares-host-logs")
}

// Let logrotate resolve includes and globs using the host's own configuration.
func inspectLogrotate(bin, conf string) (map[string]bool, error) {
	cmd := exec.Command(bin, "-d", conf)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("validate %s: %w: %s", conf, err, out)
	}
	covered := make(map[string]bool)
	// The pattern also covers files that don't exist yet, even when the
	// "considering log" entries only list other matches of the same glob.
	inPattern := false
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if pattern, ok := strings.CutPrefix(line, "rotating pattern: "); ok {
			line, inPattern = pattern, true
		} else if !strings.HasPrefix(line, "/") {
			inPattern = false
		}
		if inPattern {
			for _, pattern := range strings.Fields(line) {
				for _, path := range hostLogPaths {
					if match, _ := filepath.Match(strings.Trim(pattern, `"`), path); match {
						covered[path] = true
					}
				}
			}
		}
		if path, ok := strings.CutPrefix(line, "considering log "); ok {
			covered[path] = true
		}
	}
	return covered, nil
}

var hostLogPaths = []string{
	"/var/log/messages", "/var/log/dmesg.log", "/var/log/maillog",
	"/var/log/cron", "/var/log/boot.log", "/var/log/secure", "/var/log/spooler",
}

func hostLogrotateConfig(covered map[string]bool) string {
	var logs []string
	for _, path := range hostLogPaths {
		if !covered[path] {
			logs = append(logs, path)
		}
	}
	if len(logs) == 0 {
		return ""
	}
	return strings.Join(logs, "\n") + `
{
    daily
    rotate 7
    compress
    missingok
    notifempty
    copytruncate
}
`
}

func installHostLogrotate(bin, conf, path string) (err error) {
	dir := filepath.Dir(path)
	// A trailing tilde excludes temporary files from logrotate's directory includes.
	if info, statErr := os.Lstat(path); statErr == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected a regular file at %s", path)
		}
		backup, e := os.CreateTemp(dir, "olares-host-logs-*~")
		if e != nil {
			return e
		}
		old := backup.Name()
		if e = backup.Close(); e != nil {
			os.Remove(old)
			return e
		}
		if e = os.Rename(path, old); e != nil {
			os.Remove(old)
			return e
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, os.Rename(old, path))
			} else {
				err = os.Remove(old)
			}
		}()
	} else if !os.IsNotExist(statErr) {
		return statErr
	}

	covered, err := inspectLogrotate(bin, conf)
	if err != nil {
		return err
	}
	config := hostLogrotateConfig(covered)
	if config == "" {
		return nil
	}
	f, err := os.CreateTemp(dir, "olares-host-logs-*~")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(config)
	if err == nil {
		err = f.Chown(0, 0)
	}
	if err == nil {
		err = f.Chmod(0644)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	active, err := inspectLogrotate(bin, conf)
	if err == nil && hostLogrotateConfig(active) != "" {
		err = fmt.Errorf("logrotate did not load all host log rules from %s", path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
