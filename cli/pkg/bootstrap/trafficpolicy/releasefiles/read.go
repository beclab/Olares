// Package releasefiles verifies the Wizard's traffic documents against the
// independently shipped CLI pin before the first installation API write.
package releasefiles

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"k8s.io/klog/v2"
)

//go:embed manifest.sha256
var reviewed string

type inventory struct {
	Compiler, SourceCommit string
	Files                  []struct {
		Name, Kind, Path, SHA256, SpecDigest string
		Bytes                                int
	}
}

func digest(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }

func read(root *os.Root, path string, limit int64) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("invalid traffic document %s (size %d, limit %d)", path, info.Size(), limit)
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("replaced traffic file %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() {
		return nil, fmt.Errorf("traffic file size changed %s", path)
	}
	return data, nil
}

// Read accepts an installer root. Do not follow links even if they resolve
// within it. Keep the validated bytes for staging, never reopen by pathname.
func Read(dir string) (map[string]string, error) {
	return readPinned(dir, reviewed)
}

func readPinned(dir, pin string) (map[string]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, path := range []string{"wizard", "config", "traffic-policy"} {
		info, err := root.Lstat(path)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("missing traffic release directory or unsafe link %s", path)
		}
		root, err = root.OpenRoot(path)
		if err != nil {
			return nil, err
		}
		defer root.Close()
	}
	raw, err := read(root, "manifest.json", 64<<10)
	if err != nil {
		return nil, err
	}
	if digest(raw) != strings.TrimSpace(pin) {
		return nil, fmt.Errorf("traffic release does not match the CLI manifest pin")
	}
	var index inventory
	if err = json.Unmarshal(raw, &index); err != nil {
		return nil, err
	}
	if index.Compiler != platform.Resource.GroupVersion().String() || !regexp.MustCompile("^[0-9a-f]{40}$").MatchString(index.SourceCommit) || len(index.Files) < 2 || len(index.Files) > bundle.MaxServices+1 {
		return nil, fmt.Errorf("invalid traffic inventory")
	}
	info, err := root.Lstat("services")
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("invalid traffic services directory")
	}
	for path, want := range map[string]int{".": 3, "services": len(index.Files) - 1} {
		items, err := fs.ReadDir(root.FS(), path)
		if err != nil || len(items) != want {
			return nil, fmt.Errorf("unexpected traffic release inventory in %s", path)
		}
	}
	files, expected := map[string]string{}, map[string]string{}
	total := 0
	for _, item := range index.Files {
		id := strings.TrimSuffix(item.Name, "-v1")
		if item.Path == "platform.yaml" && item.Name == platform.Name && item.Kind == "PlatformTrafficPolicy" {
			id = "root"
		} else if id == "root" || item.Name != id+"-v1" || item.Kind != "ServiceTrafficPolicy" || item.Path != "services/"+id+".yaml" || strings.Contains(id, "/") {
			return nil, fmt.Errorf("invalid traffic document identity %q", item.Name)
		}
		total += item.Bytes
		if _, ok := files[id]; ok || item.Bytes <= 0 || item.Bytes > bundle.MaxSpecBytes || total > bundle.MaxBundleBytes {
			return nil, fmt.Errorf("duplicate or oversized traffic document %s", id)
		}
		data, err := read(root, item.Path, int64(item.Bytes))
		if err != nil {
			return nil, err
		}
		if len(data) != item.Bytes || digest(data) != item.SHA256 {
			return nil, fmt.Errorf("traffic document changed: %s", id)
		}
		if len(data)*5 >= 4*bundle.MaxSpecBytes {
			klog.Warningf("traffic document %s uses %d of %d bytes", id, len(data), bundle.MaxSpecBytes)
		}
		files[id], expected[id] = string(data), item.SpecDigest
	}
	actual, err := platform.ValidateDelivery(files)
	if err != nil {
		return nil, err
	}
	for id, want := range expected {
		if actual[id] != want {
			return nil, fmt.Errorf("traffic policy spec mismatch: %s", id)
		}
	}
	return files, nil
}
