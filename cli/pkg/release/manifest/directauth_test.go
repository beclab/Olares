package manifest

import (
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	install "github.com/beclab/Olares/cli/pkg/manifest"
	"github.com/beclab/Olares/cli/pkg/release"
)

func TestDirectAuthInstallationManifest(t *testing.T) {
	root, dist := t.TempDir(), t.TempDir()
	write := func(name, data string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile("../../../../build/direct-auth-images.py")
	if err != nil {
		t.Fatal(err)
	}
	write("build/direct-auth-images.py", string(script))
	daemon, err := os.ReadFile("../../../../daemon/.olares/Olares.yaml")
	if err != nil {
		t.Fatal(err)
	}
	write("daemon/.olares/Olares.yaml", string(daemon))
	write("framework/platform/.olares/config/cluster/deploy/live.yaml", "image: beclab/app-service:old\nimage: beclab/provider-proxy:shared\n")
	write("framework/platform/.olares/config/user/helm-charts/systemserver/templates/old.yaml", "image: beclab/system-server:old\n")
	locked := map[string]string{}
	var pins []string
	for i, repo := range []string{"auth", "envoy-gateway", "app-service", "bfl", "l4-bfl-proxy"} {
		ref := fmt.Sprintf("beclab/%s@sha256:%064x", repo, i+1)
		locked[repo] = ref
		t.Setenv("OLARES_"+strings.ToUpper(strings.ReplaceAll(repo, "-", "_"))+"_IMAGE", fmt.Sprintf("beclab/%s@sha256:%064x", repo, 100+i))
		pins = append(pins, ref)
	}
	lock, err := json.Marshal(locked)
	if err != nil {
		t.Fatal(err)
	}
	write("build/direct-auth-images.json", string(lock))
	target := fmt.Sprintf("%x.checksum.txt", md5.Sum([]byte(pins[0])))
	const daemonName = "olaresd-v1.2.3.123abcd.tar.gz"
	missingDaemon := fmt.Sprintf("/arm64/%x.checksum.txt", md5.Sum([]byte(daemonName)))
	for _, missing := range []string{"/" + target, "/arm64/" + target, missingDaemon, ""} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == missing {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintln(w, "0123456789abcdef0123456789abcdef")
		}))
		m := NewManager(root, dist, server.URL, true)
		err := m.GenerateForRelease("1.2.3", "123abcd")
		server.Close()
		path := filepath.Join(dist, "installation.manifest")
		if missing != "" {
			want := pins[0]
			if missing == missingDaemon {
				want = daemonName
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("missing %s: %v", missing, err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial manifest: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		items, err := install.ReadAll(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range append(pins, "beclab/provider-proxy:shared") {
			if items[ref] == nil {
				t.Fatalf("manifest missing %s", ref)
			}
		}
		if items["olaresd"] == nil || items["olaresd"].Filename != daemonName || len(items) != len(pins)+2 {
			t.Fatalf("unexpected references: %v", items)
		}
	}
	// A malformed checked-in lock must never fall back to runner variables.
	write("build/direct-auth-images.json", "{}")
	if err := release.RunDirectAuth(filepath.Join(root, "build/direct-auth-images.py"), "validate"); err == nil || !strings.Contains(err.Error(), "must specify exactly") {
		t.Fatalf("incomplete image lock: %v", err)
	}

}
