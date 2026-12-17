package userspace

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestNewTenantIgnoresCachedSystemServer(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"systemserver", "system-apps", ".backup", "wizard"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, n), 0700))
	}
	names, err := GetAppsFromDirectory(dir)
	require.NoError(t, err)
	require.Equal(t, []string{"system-apps", "wizard"}, names)
}
