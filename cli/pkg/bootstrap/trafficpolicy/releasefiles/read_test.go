package releasefiles

import (
	"os"
	"path/filepath"
	"testing"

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
