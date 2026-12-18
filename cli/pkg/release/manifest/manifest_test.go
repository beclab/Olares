package manifest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeInput(t *testing.T, root, name, data string) {
	t.Helper()
	path := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
}

func TestReleaseUsesOnlySelectedCheckout(t *testing.T) {
	root := t.TempDir()
	writeInput(t, root, "framework/app-service/.olares/Olares.yaml", `output:
  containers:
  - name: beclab/app-service:selected
  binaries:
  - id: k3s
    name: k3s-current
`)
	writeInput(t, root, "apps/.olares/config/service.yml", "image: 'beclab/app-service:selected'\nimage: nonexisting\n")
	// A generated ConfigMap can have a line longer than bufio.MaxScanTokenSize.
	writeInput(t, root, "framework/.olares/config/service.yaml", "data: "+strings.Repeat("x", 70000)+"\n  image: beclab/app-admission:selected\n")
	writeInput(t, root, ".worktrees/old/.olares/Olares.yaml", `output:
  binaries:
  - id: legacy
    name: old-component
`)
	writeInput(t, root, ".worktrees/old/apps/.olares/service.yaml", "image: beclab/app-service:old\n")
	writeInput(t, root, ".git/data/.olares/service.yaml", "image: beclab/app-admission:old\n")
	writeInput(t, root, "docs/example.yaml", "image: beclab/example:skip\n")
	writeInput(t, root, "framework/app-service/testdata/broken.yaml", "image: missing:fault\n")
	writeInput(t, root, "framework/app-service/testdata/Olares.yaml", "output: [")
	writeInput(t, root, "framework/.olares/config/cluster/deploy/alias.yaml", "image: docker.io/beclab/app-service:selected\n")
	writeInput(t, root, "README.md", "image: beclab/example:skip\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "0123456789abcdef0123456789abcdef")
	}))
	defer server.Close()
	out := t.TempDir()
	m := NewManager(root, out, server.URL, false)
	require.NoError(t, m.Generate())
	require.Equal(t, []string{"beclab/app-admission:selected", "beclab/app-service:selected"}, m.extractedImages)
	require.Equal(t, []BinaryOutput{{ID: "k3s", Name: "k3s-current"}}, m.extractedComponents)
	data, err := os.ReadFile(filepath.Join(out, "installation.manifest"))
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 3)
	require.Contains(t, lines[0], "k3s-current,")
	require.True(t, strings.HasSuffix(lines[1], ",beclab/app-admission:selected"))
	require.True(t, strings.HasSuffix(lines[2], ",beclab/app-service:selected"))
}

func TestInvalidReleaseInputStopsPackaging(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	writeInput(t, root, "apps/.olares/a.yaml", "image: beclab/app-service:selected")
	writeInput(t, root, "framework/.olares/Olares.yaml", "output: [")
	m := NewManager(root, out, "", false)
	require.ErrorContains(t, m.Generate(), "Olares.yaml")
	require.NoFileExists(t, filepath.Join(out, "installation.manifest"))
	require.ErrorIs(t, NewManager(filepath.Join(root, "absent"), out, "", false).scan(), os.ErrNotExist)
}

func TestQualifiedImageWithoutShortAliasIsPreserved(t *testing.T) {
	root := t.TempDir()
	writeInput(t, root, "framework/app/.olares/config/cluster/deploy/worker.yaml", "image: docker.io/org/worker:2\nimage: registry.example.org/org/worker:2\n")
	m := NewManager(root, t.TempDir(), "", false)
	require.NoError(t, m.scan())
	require.Equal(t, []string{"docker.io/org/worker:2", "registry.example.org/org/worker:2"}, m.extractedImages)
}

func TestContainerStartingWithImageIsPackaged(t *testing.T) {
	root := t.TempDir()
	writeInput(t, root, "framework/integration/.olares/config/cluster/deploy/integration_deploy.yaml", `containers:
  - image: beclab/integration-server:0.0.4
    name: integration
  - name: proxy
    image: beclab/provider-proxy:0.1.2
`)
	m := NewManager(root, t.TempDir(), "", false)
	require.NoError(t, m.scan())
	require.Equal(t, []string{"beclab/integration-server:0.0.4", "beclab/provider-proxy:0.1.2"}, m.extractedImages)
}

func TestEmptyChecksumResponseStopsPackaging(t *testing.T) {
	root := t.TempDir()
	writeInput(t, root, "apps/.olares/config/service.yml", "image: beclab/app-service:selected\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "  ")
	}))
	defer server.Close()
	m := NewManager(root, t.TempDir(), server.URL, true)
	require.ErrorContains(t, m.Generate(), "empty checksum response")
}

func TestTemplateImageUsesSelectedBackupVersion(t *testing.T) {
	root := t.TempDir()
	path := "framework/backup-server/.olares/config/cluster/deploy/backup_server.yaml"
	image := "image: beclab/backup-server:v{{ $backupVersion }}\n"
	writeInput(t, root, path, image)
	m := NewManager(root, t.TempDir(), "", false)
	require.ErrorContains(t, m.scan(), "backup version not found")
	writeInput(t, root, path, `{{ $backupVersion := "0.3.75" }}`+"\n"+image)
	require.NoError(t, m.scan())
	require.Equal(t, []string{"beclab/backup-server:v0.3.75"}, m.extractedImages)
}

func TestStrictReleaseRejectsMissingImage(t *testing.T) {
	root := t.TempDir()
	writeInput(t, root, "framework/.olares/config/cluster/deploy/appservice_deploy.yaml", "image: beclab/app-service:selected\n")
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	for _, ignore := range []bool{true, false} {
		m := NewManager(root, t.TempDir(), server.URL, ignore)
		require.ErrorContains(t, m.Generate(), "got empty checksum for image beclab/app-service:selected")
	}
}

func TestDailyReleaseUsesSourceRepository(t *testing.T) {
	root := t.TempDir()
	t.Chdir(t.TempDir())
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		return strings.TrimSpace(string(b))
	}
	git("init", "--quiet")
	oid := git("hash-object", "-w", "--stdin")
	git("tag", "1.12.9-20261215", oid)
	git("tag", "1.12.9-20261214", oid)
	git("tag", "ignore", oid)
	m := NewManager(root, t.TempDir(), "", false)
	got, err := m.patchComponent(BinaryOutput{ID: "olaresd", Name: "olaresd-#__VERSION__#__RELEASE_ID_SUFFIX__"})
	require.NoError(t, err)
	require.Equal(t, "olaresd-1.12.9-20261215."+git("rev-parse", "--short=7", oid), got.Name)
}

func TestControllerManifestRequiresBothArchitectures(t *testing.T) {
	const image = "beclab/app-service@sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := t.TempDir()
	writeInput(t, root, "framework/app-service/.olares/config/cluster/deploy/appservice_deploy.yaml", "image: "+image+"\n")
	for _, missing := range []string{"amd64", "arm64", ""} {
		t.Run("missing-"+missing, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				arch := "amd64"
				if strings.HasPrefix(r.URL.Path, "/arm64/") {
					arch = "arm64"
				}
				if arch == missing {
					http.NotFound(w, r)
					return
				}
				fmt.Fprintln(w, "0123456789abcdef0123456789abcdef")
			}))
			defer server.Close()
			out := t.TempDir()
			err := NewManager(root, out, server.URL, true).Generate()
			if missing != "" {
				require.ErrorContains(t, err, "checksum for image "+image)
				require.NoFileExists(t, filepath.Join(out, "installation.manifest"))
				return
			}
			require.NoError(t, err)
			raw, err := os.ReadFile(filepath.Join(out, "installation.manifest"))
			require.NoError(t, err)
			require.Contains(t, string(raw), image)
			require.Equal(t, 2, strings.Count(string(raw), "0123456789abcdef0123456789abcdef"))
		})
	}
}

func TestKubeSphereReleaseInput(t *testing.T) {
	root := t.TempDir()
	writeInput(t, root, "cli/pkg/kubesphere/plugins/files/build/ks-core/templates/ks-apiserver.yml", "image: beclab/ks-apiserver:sample")
	m := NewManager(root, t.TempDir(), "", false)
	require.NoError(t, m.scan())
	require.Equal(t, []string{"beclab/ks-apiserver:sample"}, m.extractedImages)
}

func TestMeshCheckoutIncludesReleaseArtifacts(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	require.NoError(t, err)
	m := NewManager(root, t.TempDir(), "", false)
	require.NoError(t, m.scan())
	for _, repo := range []string{"app-service", "app-admission", "linkerd-pki-guardian", "bfl", "l4-bfl-proxy", "auth", "market-backend", "user-service", "integration-server", "files-server", "middleware-operator", "sys-event", "backup-server"} {
		found := false
		for _, image := range m.extractedImages {
			name, _, _ := strings.Cut(image, "@")
			name, _, _ = strings.Cut(name, ":")
			if name == "beclab/"+repo {
				found = true
				break
			}
		}
		require.True(t, found, "missing archive input for %s", repo)
	}
	require.Contains(t, m.extractedImages, "beclab/ks-apiserver:0.0.37")
}
