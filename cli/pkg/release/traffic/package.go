// Package traffic builds the same immutable Helm input for both release entry points.
package traffic

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const chart = "traffic-policy-controller"

type object = map[string]any

type bundle struct {
	objects      map[string]object
	capabilities map[string]map[string]bool
}

// Package validates the full release before replacing any previous output.
// Keep untrusted declaration text outside templates, including strings with braces.
func Package(root, dist string) error {
	src := filepath.Join(root, "framework/app-service/.olares/config", chart)
	raw, err := compile(root, src)
	if err != nil {
		return fmt.Errorf("package access grants: %w", err)
	}
	base := filepath.Join(dist, "wizard/config")
	if err = os.MkdirAll(base, 0755); err != nil {
		return err
	}
	dst := filepath.Join(base, chart)
	if old, e := os.Stat(dst); e == nil {
		origin, e := os.Stat(src)
		if e != nil || os.SameFile(old, origin) {
			return fmt.Errorf("traffic chart output overlaps source")
		}
	}
	tmp, err := os.MkdirTemp(base, ".traffic-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err = os.CopyFS(tmp, os.DirFS(src)); err != nil {
		return err
	}
	if err = os.Chmod(tmp, 0755); err != nil {
		return err
	}
	file := filepath.Join(tmp, "Chart.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	data = fmt.Appendf(data, "\nannotations:\n  access.olares.io/bundle: \"%x\"\n", sha256.Sum256(raw))
	if err = os.WriteFile(file, data, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "grants.json"), raw, 0644); err != nil {
		return err
	}
	// Only the generated chart directory is replaced. Stale grants must not survive.
	if err = os.RemoveAll(dst); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func requirements(root, src string) (map[string]string, error) {
	core := map[string]string{}
	list, err := os.ReadFile(filepath.Join(src, "required.txt"))
	if err != nil {
		return nil, err
	}
	for _, component := range strings.Fields(string(list)) {
		if !filepath.IsLocal(component) {
			return nil, fmt.Errorf("invalid required component %q", component)
		}
		p := filepath.Join(root, component, ".olares/config/cluster/access-required.yaml")
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var required map[string][]string
		if err = yaml.Unmarshal(data, &required); err != nil || len(required) == 0 {
			return nil, fmt.Errorf("invalid requirements in %s: %v", p, err)
		}
		for set, names := range required {
			if set == "" || len(names) == 0 || core["AppCapabilitySet/"+set] != "" {
				return nil, fmt.Errorf("invalid or duplicate requirement for set %q", set)
			}
			core["AppCapabilitySet/"+set] = set
			for _, name := range names {
				key := "AppAccessPolicy/" + name
				if name == "" || core[key] != "" {
					return nil, fmt.Errorf("duplicate requirement %s", key)
				}
				core[key] = set
			}
		}
	}
	if len(core) == 0 {
		return nil, fmt.Errorf("empty core requirements")
	}
	return core, nil
}

func compile(root, src string) ([]byte, error) {
	core, err := requirements(root, src)
	if err != nil {
		return nil, err
	}
	b := bundle{objects: map[string]object{}, capabilities: map[string]map[string]bool{}}
	for _, module := range []string{"apps", "framework", "daemon", "infrastructure", "platform", "vendor"} {
		err = filepath.WalkDir(filepath.Join(root, module), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() || d.Name() != ".olares" {
				return nil
			}
			dir := filepath.Join(path, "config/cluster/access")
			if info, e := os.Lstat(dir); os.IsNotExist(e) {
				return filepath.SkipDir
			} else if e != nil || !info.IsDir() {
				return fmt.Errorf("invalid grant directory %s", dir)
			}
			if e := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					return nil
				}
				if !d.Type().IsRegular() {
					return fmt.Errorf("unsupported grant file %s", path)
				}
				if filepath.Ext(path) != ".yaml" {
					return fmt.Errorf("expected .yaml grant in %s", path)
				}
				if err := b.read(path); err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				return nil
			}); e != nil {
				return e
			}
			return filepath.SkipDir
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	for _, key := range slices.Backward(slices.Sorted(maps.Keys(core))) {
		if b.objects[key] == nil {
			return nil, fmt.Errorf("missing required access declaration %s", key)
		}
	}
	result := map[string]object{}
	for key, obj := range b.objects {
		spec, _ := obj["spec"].(object)
		if obj["kind"] == "AppAccessPolicy" {
			system, _ := spec["system"].(object)
			target, _ := system["targetRef"].(string)
			caps, _ := system["capabilities"].([]any)
			if spec["desiredState"] != "Active" || len(spec) != 2 || target == "" || len(caps) == 0 {
				return nil, fmt.Errorf("invalid system policy or target for %s", key)
			}
			if core[key] != "" && core[key] != target {
				return nil, fmt.Errorf("expected %s to target %s", key, core[key])
			}
			available := b.capabilities[target]
			if available == nil {
				return nil, fmt.Errorf("invalid target for %s", key)
			}
			for _, value := range caps {
				name, _ := value.(string)
				if !available[name] {
					return nil, fmt.Errorf("unknown capability %v in %s targeting %s", value, key, target)
				}
			}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return nil, err
		}
		result[key] = object{"entry": object{"hash": fmt.Sprintf("%x", sha256.Sum256(raw)), "core": core[key] != ""}, "object": obj}
	}
	return json.Marshal(result)
}

func (b bundle) read(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var obj object
		if err := dec.Decode(&obj); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if obj == nil {
			continue
		}
		meta, _ := obj["metadata"].(object)
		spec, _ := obj["spec"].(object)
		kind, _ := obj["kind"].(string)
		name, _ := meta["name"].(string)
		if obj["apiVersion"] != "access.olares.io/v1alpha2" || len(obj) != 4 || len(meta) != 2 || name == "" || meta["namespace"] != "os-app-access" || len(spec) == 0 || kind != "AppCapabilitySet" && kind != "AppAccessPolicy" {
			return fmt.Errorf("invalid access declaration")
		}
		key := kind + "/" + name
		if b.objects[key] != nil {
			return fmt.Errorf("duplicate access declaration %s", key)
		}
		if kind == "AppCapabilitySet" {
			caps, _ := spec["capabilities"].([]any)
			if len(caps) == 0 {
				return fmt.Errorf("empty capabilities in %s", key)
			}
			seen := map[string]bool{}
			for _, v := range caps {
				cap, _ := v.(object)
				n, _ := cap["name"].(string)
				if n == "" || seen[n] {
					return fmt.Errorf("invalid or duplicate capability in %s", key)
				}
				seen[n] = true
				if _, ok := cap["pathType"]; !ok {
					cap["pathType"] = "Exact"
				}
			}
			b.capabilities[name] = seen
		}
		b.objects[key] = obj
	}
}
