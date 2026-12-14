package releasefiles

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"github.com/stretchr/testify/require"
)

func TestReviewedWizardInventory(t *testing.T) {
	const source = "../../../../../build/base-package"
	const rel = "wizard/config/traffic-policy"
	docs, err := Read(source)
	require.NoError(t, err)
	require.NotEmpty(t, docs["root"])
	require.NotEmpty(t, docs["files"])
	for _, tc := range []string{"changed", "missing", "extra", "bad manifest", "swapped", "symlink", "linked directory", "oversized", "longer", "linked services"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			base := filepath.Join(dir, rel)
			require.NoError(t, os.CopyFS(base, os.DirFS(filepath.Join(source, rel))))
			file := filepath.Join(base, "services/files.yaml")
			switch tc {
			case "changed":
				raw := []byte(docs["files"])
				raw[len(raw)-1] ^= 1
				require.NoError(t, os.WriteFile(file, raw, 0600))
			case "missing":
				require.NoError(t, os.Rename(file, filepath.Join(dir, "missing")))
			case "extra":
				require.NoError(t, os.WriteFile(filepath.Join(base, "unexpected.yaml"), nil, 0600))
			case "swapped":
				require.NoError(t, os.Rename(file, file+".other"))
			case "bad manifest":
				require.NoError(t, os.WriteFile(filepath.Join(base, "manifest.json"), []byte("{}"), 0600))
			case "oversized":
				require.NoError(t, os.Truncate(file, 1<<20+1))
			case "longer":
				require.NoError(t, os.Truncate(file, int64(len(docs["files"])+1)))
			default:
				if tc == "linked directory" {
					file = base
				}
				if tc == "linked services" {
					file = filepath.Dir(file)
				}
				target := filepath.Join(dir, "renamed")
				require.NoError(t, os.Rename(file, target))
				require.NoError(t, os.Symlink(target, file))
			}
			_, err := Read(dir)
			require.Error(t, err)
		})
	}
}

// Exercise the actual packager's explicit refresh mode in a disposable tree.
// Whitespace changes delivery bytes without changing the service spec.
func TestPackagerAndInstallerSizeBoundary(t *testing.T) {
	const repo = "../../../../.."
	tree := t.TempDir()
	root := filepath.Join(tree, "build/base-package")
	const rel = "wizard/config/traffic-policy"
	require.NoError(t, os.CopyFS(filepath.Join(root, rel), os.DirFS(filepath.Join(repo, "build/base-package", rel))))
	script := filepath.Join(tree, "build/traffic_policy.py")
	code, err := os.ReadFile(filepath.Join(repo, "build/traffic_policy.py"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(script, code, 0600))
	pins := filepath.Join(tree, "cli/pkg/bootstrap/trafficpolicy/releasefiles")
	require.NoError(t, os.MkdirAll(pins, 0755))
	path := filepath.Join(root, rel, "services/market.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, n := range []int{bundle.MaxSpecBytes - 1, bundle.MaxSpecBytes, bundle.MaxSpecBytes + 1} {
		require.NoError(t, os.WriteFile(path, append(raw, bytes.Repeat([]byte{' '}, n-len(raw))...), 0600))
		out, err := exec.Command("python3", script, "--refresh", strings.Repeat("a", 40)).CombinedOutput()
		if n > bundle.MaxSpecBytes {
			require.Error(t, err)
			require.Contains(t, string(out), "exceeds")
			_, err = Read(root)
			require.Error(t, err)
			continue
		}
		require.NoError(t, err, "%s", out)
		require.Contains(t, string(out), "warning:")
		pinned, err := os.ReadFile(filepath.Join(pins, "manifest.sha256"))
		require.NoError(t, err)
		docs, err := readPinned(root, string(pinned))
		require.NoError(t, err)
		require.Len(t, docs["market"], n)
		_, err = Read(root)
		require.ErrorContains(t, err, "CLI manifest pin")
	}
}
