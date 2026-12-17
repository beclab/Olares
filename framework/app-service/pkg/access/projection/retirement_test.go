package projection

import (
	"github.com/stretchr/testify/require"
	"os"
	"testing"
)

func TestRetiredTenantTemplatesAreAbsent(t *testing.T) {
	for _, name := range []string{"Chart.yaml", "templates/permission.yaml", "templates/proxy.yaml", "templates/systemserver_deploy.yaml"} {
		_, err := os.Stat("../../../../system-server/.olares/config/user/helm-charts/systemserver/" + name)
		require.ErrorIs(t, err, os.ErrNotExist, name)
	}
}
