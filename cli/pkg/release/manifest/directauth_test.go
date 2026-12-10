package manifest

import (
	"crypto/md5"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	install "github.com/beclab/Olares/cli/pkg/manifest"
	"github.com/stretchr/testify/require"
)

// Exercise the manifest writer called by the release CI. Only the CDN transport
// is replaced with a local checksum fixture.
func TestDirectAuthInstallationManifest(t *testing.T) {
	writer, err := filepath.Abs("../../../../build/build-manifest.sh")
	require.NoError(t, err)
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "curl"), []byte(`#!/bin/sh
case "$2" in
  "https://cdn.olares.com/$MISSING") echo "missing $MISSING" >&2; exit 22 ;;
  https://cdn.olares.com/*.checksum.txt) echo 0123456789abcdef0123456789abcdef ;;
  *) exit 2 ;;
esac
`), 0755))
	if runtime.GOOS == "darwin" {
		require.NoError(t, os.WriteFile(filepath.Join(bin, "sed"), []byte("#!/bin/sh\nif [ \"$1\" = -i ]; then shift; exec /usr/bin/sed -i '' \"$@\"; fi\nexec /usr/bin/sed \"$@\"\n"), 0755))
	}
	var images []string
	for i, repo := range []string{"auth", "envoy-gateway", "app-service", "bfl", "l4-bfl-proxy", "system-server", "provider-proxy"} {
		images = append(images, fmt.Sprintf("beclab/%s@sha256:%064x", repo, i+1))
	}
	const daemon = "olaresd-v1.2.3.123abcd.tar.gz"
	checksumKey := func(ref string) string { return fmt.Sprintf("%x.checksum.txt", md5.Sum([]byte(ref))) }
	for _, missing := range []string{checksumKey(images[0]), "arm64/" + checksumKey(images[0]), "arm64/" + checksumKey(daemon), ""} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "images.mf"), []byte(strings.Join(images, "\n")+"\n"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "components"), []byte(daemon+",pkg/components,,,olaresd\n"), 0644))
		path := filepath.Join(dir, "installation.manifest")
		cmd := exec.Command("bash", writer, path)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "MISSING="+missing)
		out, err := cmd.CombinedOutput()
		if missing != "" {
			require.Error(t, err, "missing checksum %s was accepted", missing)
			require.Contains(t, string(out), strings.TrimSuffix(missing, ".checksum.txt"))
			continue
		}
		require.NoError(t, err, "%s", out)
		items, err := install.ReadAll(path)
		require.NoError(t, err)
		require.Len(t, items, len(images)+1)
		require.Equal(t, daemon, items["olaresd"].Filename)
		for _, id := range append(images, "olaresd") {
			require.NotNil(t, items[id], id)
			require.Equal(t, "0123456789abcdef0123456789abcdef", items[id].URL.AMD64.Checksum)
			require.Equal(t, "0123456789abcdef0123456789abcdef", items[id].URL.ARM64.Checksum)
		}
	}
}
