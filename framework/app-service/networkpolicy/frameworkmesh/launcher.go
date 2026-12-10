package frameworkmesh

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FreshTenantApps selects charts for direct-auth installations. The release
// archive also carries the old systemserver chart for compatibility.
func FreshTenantApps(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Name() == "systemserver" {
			if !e.IsDir() {
				return nil, fmt.Errorf("unexpected non-directory systemserver chart")
			}
			continue
		}
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// DirectTenantAuth reports which auth receiver the target release will install.
// An incomplete or unknown chart must not enable the legacy tenant proxy.
func DirectTenantAuth(root string) (bool, error) {
	auth, err := os.ReadFile(filepath.Join(root, "apps", "auth", "templates", "auth_deploy.yaml"))
	if err != nil {
		return false, err
	}
	var direct, legacy bool
	for _, line := range strings.Split(string(auth), "\n") {
		switch strings.TrimSpace(line) {
		case "externalName: authelia-backend.os-framework.svc.cluster.local":
			direct = true
		case "externalName: authelia-backend.user-system-{{ .Values.bfl.username }}.svc.cluster.local":
			legacy = true
		}
	}
	if direct == legacy {
		return false, fmt.Errorf("expected one supported tenant Auth receiver")
	}
	return direct, nil
}

func CheckFreshTenantCharts(root string) error {
	direct, err := DirectTenantAuth(root)
	if err != nil {
		return err
	}
	if !direct {
		return fmt.Errorf("tenant Auth template lacks the direct receiver contract")
	}
	return nil
}

// LauncherEnrollmentChart is installed under the launcher's release name so
// the full chart retains the RoleBindings and their UIDs on the next revision.
const LauncherEnrollmentChart = "launcher-policy"

func InstallLauncher(previousChart string, enroll, waitPolicies, launch func() error) error {
	switch previousChart {
	case "", LauncherEnrollmentChart:
		if err := enroll(); err != nil {
			return fmt.Errorf("enroll launcher policies: %w", err)
		}
	case "launcher":
		// Replacing a full release with the enrollment chart would delete workloads.
	default:
		return fmt.Errorf("unexpected chart %q in launcher release", previousChart)
	}
	if err := waitPolicies(); err != nil {
		return err
	}
	return launch()
}
