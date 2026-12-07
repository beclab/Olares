package frameworkmesh

import (
	"fmt"
	"os"
	"path/filepath"
)

// CheckFreshTenantCharts refuses mixed chart generations before any tenant release is installed.
func CheckFreshTenantCharts(root string) error {
	_, err := os.Lstat(filepath.Join(root, "apps", "systemserver"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect tenant chart bundle: %w", err)
	}
	return fmt.Errorf("fresh tenant bundle contains the retired systemserver chart")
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
