package containerd

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/sys/unix"
	"k8s.io/apimachinery/pkg/util/validation"
)

const zotHostsMarker = "# Managed by Olares zot node pull\n"

// ReconcileZotRegistryHosts replaces only the aliases managed by olaresd.
// The Service address is the upstream, never a separate image namespace.
func ReconcileZotRegistryHosts(hosts []string, endpoint string, password []byte) error {
	registryConfigMu.Lock()
	defer registryConfigMu.Unlock()

	desired := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		if !strings.HasPrefix(host, "registry.") || len(validation.IsDNS1123Subdomain(host)) != 0 {
			return fmt.Errorf("invalid zot registry hostname %q", host)
		}
		desired[host] = true
	}

	if len(desired) != 0 {
		if err := os.MkdirAll(certsDDir, 0755); err != nil {
			return err
		}
	}
	if err := checkZotRegistryDir(certsDDir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	auth := base64.StdEncoding.EncodeToString(append([]byte("olares-node:"), password...))
	contents := []byte(fmt.Sprintf("%sserver = %q\ncapabilities = [\"pull\", \"resolve\"]\n[header]\n  Authorization = [\"Basic %s\"]\n",
		zotHostsMarker, "http://"+endpoint, auth))
	var failures []error
	names := make([]string, 0, len(desired))
	for host := range desired {
		names = append(names, host)
	}
	sort.Strings(names)
	for _, host := range names {
		if err := reconcileZotHostsFile(host, contents); err != nil {
			failures = append(failures, err)
		}
	}

	dirs, err := os.ReadDir(certsDDir)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, dir := range dirs {
		if !dir.IsDir() || desired[dir.Name()] {
			continue
		}
		path := registryHostsPath(dir.Name())
		file, err := readZotHostsFile(path)
		if err != nil || !bytes.HasPrefix(file, []byte(zotHostsMarker)) {
			continue
		}
		if err := checkZotRegistryDir(registryDir(dir.Name())); err != nil {
			failures = append(failures, err)
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
			continue
		}
		if err := os.Remove(registryDir(dir.Name())); err != nil &&
			!errors.Is(err, unix.ENOTEMPTY) && !errors.Is(err, unix.EEXIST) && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func reconcileZotHostsFile(host string, contents []byte) error {
	dir, path := registryDir(host), registryHostsPath(host)
	if err := checkZotRegistryDir(dir); errors.Is(err, os.ErrNotExist) {
		return replaceRegistryHostsFile(host, contents)
	} else if err != nil {
		return err
	}
	current, err := readZotHostsFile(path)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(current, []byte(zotHostsMarker)) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return fmt.Errorf("refusing to overwrite existing registry configuration in %s", dir)
		}
	}
	if bytes.Equal(current, contents) {
		info, err := os.Lstat(path)
		if err == nil && info.Mode().Perm() == 0600 {
			return nil
		}
	}
	return replaceRegistryHostsFile(host, contents)
}

func checkZotRegistryDir(path string) error {
	var info unix.Stat_t
	if err := unix.Lstat(path, &info); err != nil {
		return &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if info.Mode&unix.S_IFMT != unix.S_IFDIR || int(info.Uid) != os.Geteuid() || info.Mode&0022 != 0 {
		return fmt.Errorf("refusing untrusted directory %s", path)
	}
	return nil
}

func readZotHostsFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, err
	}
	return os.ReadFile(path)
}

func ensureRegistryNotZotManaged(registry string) error {
	data, err := readZotHostsFile(registryHostsPath(registry))
	if err != nil {
		return err
	}
	if bytes.HasPrefix(data, []byte(zotHostsMarker)) {
		return fiber.NewError(fiber.StatusConflict, "registry configuration is managed by Olares zot")
	}
	return nil
}
