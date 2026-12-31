package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/commands"
)

func TestDownloadCLISkipsExactInstalledVersionWithoutOverride(t *testing.T) {
	version := semver.MustParse("1.12.7-20260922")
	i := NewDownloadCLI().(*downloadCLI)
	i.installedVersion = func() (*semver.Version, error) { return version, nil }
	res, err := i.Execute(context.Background(), state.UpgradeTarget{
		Version: *version,
	})
	if err != nil || !res.(ExecutionRes).Finished() {
		t.Fatalf("skip already installed CLI: result=%v error=%v", res, err)
	}
}

func TestDownloadCLIRetriesTruncatedResponseWithoutLeavingPartialArchive(t *testing.T) {
	var archive bytes.Buffer
	gzipWriter := gzip.NewWriter(&archive)
	tarWriter := tar.NewWriter(gzipWriter)
	binary := []byte("cli-binary")
	if err := tarWriter.WriteHeader(&tar.Header{Name: "olares-cli", Mode: 0755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("truncated"))
			return
		}
		_, _ = w.Write(archive.Bytes())
	}))
	defer server.Close()

	oldBaseDir := commands.TERMINUS_BASE_DIR
	commands.TERMINUS_BASE_DIR = t.TempDir()
	t.Cleanup(func() { commands.TERMINUS_BASE_DIR = oldBaseDir })
	version := semver.MustParse("1.12.7-20260922")
	i := NewDownloadCLI().(*downloadCLI)
	i.installedVersion = func() (*semver.Version, error) { return semver.MustParse("1.12.7-20260916"), nil }
	res, err := i.Execute(context.Background(), state.UpgradeTarget{Version: *version, CliURL: server.URL})
	if err != nil || !res.(ExecutionRes).Finished() {
		t.Fatalf("download CLI: result=%v error=%v", res, err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("download attempts = %d, want 2", got)
	}
	destDir := filepath.Join(commands.TERMINUS_BASE_DIR, "pkg", "components")
	got, err := os.ReadFile(filepath.Join(destDir, "olares-cli-v"+version.Original()))
	if err != nil || !bytes.Equal(got, binary) {
		t.Fatalf("downloaded binary = %q, error = %v", got, err)
	}
	partials, err := filepath.Glob(filepath.Join(destDir, "*.part*"))
	if err != nil || len(partials) != 0 {
		t.Fatalf("partial archives = %v, error = %v", partials, err)
	}
}

func TestCLIReleaseCacheAndSameVersionHotfix(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		version := "1.12.9"
		if r.URL.Path == "/broken" {
			version = "1.12.8"
		}
		binary := []byte("#!/bin/sh\necho 'olares-cli version " + version + "'\n# " + r.URL.Path + "\n")
		gz := gzip.NewWriter(w)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: "olares-cli", Size: int64(len(binary)), Mode: 0755}); err != nil {
			t.Error(err)
		}
		tw.Write(binary)
		tw.Close()
		gz.Close()
	}))
	defer server.Close()
	base := t.TempDir()
	prev := commands.TERMINUS_BASE_DIR
	commands.TERMINUS_BASE_DIR = base
	t.Cleanup(func() { commands.TERMINUS_BASE_DIR = prev })
	destination := filepath.Join(base, "installed-cli")
	version := semver.MustParse("1.12.9")
	download := NewDownloadCLI().(*downloadCLI)
	download.installedVersion = func() (*semver.Version, error) { return version, nil }
	for index, tc := range []struct {
		path string
		want int32
	}{
		{"/build-a", 1}, {"/build-a", 1}, {"/build-b", 2}, {"/build-b", 2},
	} {
		target := state.UpgradeTarget{Version: *version, CliURL: server.URL + tc.path}
		if _, err := download.Execute(t.Context(), target); err != nil {
			t.Fatal(err)
		}
		if err := installSelectedCLI(t.Context(), target, destination); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(destination)
		if err != nil || !bytes.Contains(data, []byte(tc.path)) || requests.Load() != tc.want {
			t.Fatalf("iteration %d installed %q, requests %d: %v", index, data, requests.Load(), err)
		}
		if !cliMatches(target, version, destination) {
			t.Fatal("installed binary not recognized")
		}
	}
	broken := state.UpgradeTarget{Version: *version, CliURL: server.URL + "/broken"}
	if err := installSelectedCLI(t.Context(), broken, destination); err == nil {
		t.Fatal("wrong-version release installed")
	}
	if got, err := os.ReadFile(destination); err != nil || !bytes.Contains(got, []byte("/build-b")) {
		t.Fatal("lost previously installed CLI")
	}
	if src := cliSource(broken); src.Matches(src.Path) {
		t.Fatal("bad CLI is still eligible for reuse")
	}
}

func TestBootstrapRefreshesPinnedCLIWithoutRestartingSameVersionDaemon(t *testing.T) {
	f := fakeBootstrap(t, "1.12.9", "1.12.9")
	if err := Bootstrap(t.Context(), BootstrapRequest{Version: "1.12.9", CliURL: "https://example.invalid/hotfix"}); err != nil {
		t.Fatal(err)
	}
	if len(f.phases) != 2 || f.cliArgs != nil {
		t.Fatalf("phases %v, args %v", f.phases, f.cliArgs)
	}
}
