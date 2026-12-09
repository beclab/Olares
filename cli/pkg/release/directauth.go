package release

import (
	"os"
	"path/filepath"
)

// HasDirectAuth identifies source checkouts that retire the tenant system-server chart.
func HasDirectAuth(repo string) (bool, error) {
	_, err := os.Stat(filepath.Join(repo, "framework/app-gateway/.olares/config/cluster/deploy/direct-auth-admission.yaml"))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
