package terminus

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/beclab/Olares/cli/pkg/files"
)

func TestWizardReleaseCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		payload := []byte(r.URL.Path)
		gz := gzip.NewWriter(w)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: "installation.manifest", Mode: 0644, Size: int64(len(payload))}); err != nil {
			t.Error(err)
		}
		tw.Write(payload)
		tw.Close()
		gz.Close()
	}))
	defer server.Close()
	wizard := &files.KubeBinary{ID: "install-wizard", BaseDir: t.TempDir(), FileName: "install-wizard-v1.12.9.tar.gz"}
	for i, tc := range []struct {
		path     string
		requests int32
	}{
		{"/first", 1}, {"/first", 1}, {"/hotfix", 2}, {"/hotfix", 3}, {"/hotfix", 4},
	} {
		wizard.Url = server.URL + tc.path
		if i == 3 {
			if err := os.WriteFile(wizard.Path(), []byte("corrupt"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		if i == 4 {
			if err := os.Remove(wizard.Path() + ".source"); err != nil {
				t.Fatal(err)
			}
		}
		manifest := filepath.Join(wizard.BaseDir, "installation.manifest")
		if err := os.Remove(manifest); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := fetchWizard(wizard); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(manifest)
		if err != nil || !bytes.Equal(got, []byte(tc.path)) || requests.Load() != tc.requests {
			t.Fatalf("iteration %d: manifest %q requests %d err %v", i, got, requests.Load(), err)
		}
	}
}
