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

	"github.com/beclab/Olares/cli/pkg/release/manifest"
	dockerref "github.com/containerd/containerd/reference/docker"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

const chart = "traffic-policy-controller"

type object = map[string]any

type bundle struct {
	objects      map[string]object
	capabilities map[string]map[string]object
}

// The deployment contains Helm directives. Select the app-service container,
// not a registry prefix or an unrelated image in another workload.
func controllerImage(root string) (string, string, error) {
	const file = "framework/app-service/.olares/config/cluster/deploy/appservice_deploy.yaml"
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return "", "", err
	}
	var image string
	indent := -1
	for line := range strings.Lines(string(data)) {
		field := strings.TrimSpace(line)
		depth := len(line) - len(strings.TrimLeft(line, " "))
		if field == "- name: app-service" {
			indent = depth
			continue
		}
		if depth <= indent && field != "" && !strings.HasPrefix(field, "#") {
			indent = -1
		}
		if indent < 0 || depth != indent+2 || !strings.HasPrefix(field, "image:") {
			continue
		}
		if image != "" {
			return "", "", fmt.Errorf("ambiguous app-service image in %s", file)
		}
		image = strings.TrimSpace(strings.TrimPrefix(field, "image:"))
		image = strings.Trim(strings.Trim(image, "'"), "\"")
		if image == "" || strings.EqualFold(strings.TrimSpace(image), "nonexisting") {
			return "", "", fmt.Errorf("missing app-service image in %s", file)
		}
	}
	// Preserve the literal archive key. appVersion is only display metadata.
	ref, err := dockerref.ParseDockerRef(image)
	if err != nil {
		return "", "", fmt.Errorf("invalid app-service image in %s: %w", file, err)
	}
	if d, ok := ref.(dockerref.Digested); ok {
		return image, d.Digest().String(), nil
	}
	if t, ok := ref.(dockerref.Tagged); ok {
		return image, t.Tag(), nil
	}
	return "", "", fmt.Errorf("missing app-service version in %s", file)
}

func proxyImage(root string) (string, error) {
	const file = "framework/l4-bfl-proxy/.olares/Olares.yaml"
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return "", err
	}
	var m manifest.OlaresManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return "", fmt.Errorf("%s: %w", file, err)
	}
	if len(m.Output.Containers) != 1 {
		return "", fmt.Errorf("expected one proxy image in %s", file)
	}
	image := strings.TrimSpace(m.Output.Containers[0].Name)
	if _, err := dockerref.ParseDockerRef(image); err != nil {
		return "", fmt.Errorf("invalid proxy image in %s: %w", file, err)
	}
	return image, nil
}

// Package builds the controller chart before replacing any previous output.
// Keep untrusted declaration text outside templates, including strings with braces.
func Package(root, dist string) error {
	image, version, err := controllerImage(root)
	if err != nil {
		return err
	}
	l4, err := proxyImage(root)
	if err != nil {
		return err
	}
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
	const unpublished = `appVersion: "unpublished"`
	if bytes.Count(data, []byte(unpublished)) != 1 {
		return fmt.Errorf("unexpected controller chart version")
	}
	data = bytes.Replace(data, []byte(unpublished), []byte(fmt.Sprintf("appVersion: %q", version)), 1)
	data = fmt.Appendf(data, "\nannotations:\n  access.olares.io/bundle: \"%x\"\n", sha256.Sum256(raw))
	data = fmt.Appendf(data, "  access.olares.io/controller-image: %q\n", image)
	data = fmt.Appendf(data, "  access.olares.io/l4-image: %q\n", l4)
	if err = os.WriteFile(file, data, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "grants.json"), raw, 0644); err != nil {
		return err
	}
	// Only the generated chart directory is replaced. Stale grants must not survive.
	old, err := os.MkdirTemp(base, ".previous-traffic-")
	if err != nil {
		return err
	}
	backup := filepath.Join(old, chart)
	if err = os.Rename(dst, backup); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(old)
		return err
	}
	if err = os.Rename(tmp, dst); err != nil {
		if restore := os.Rename(backup, dst); restore != nil && !os.IsNotExist(restore) {
			return fmt.Errorf("restore %s: %v after %w", backup, restore, err)
		}
		_ = os.Remove(old)
		return err
	}
	return os.RemoveAll(old)
}

type dependencies struct {
	Schema    int                 `yaml:"schemaVersion"`
	Grants    map[string][]string `yaml:"grants"`
	Receivers []object            `yaml:"receivers"`
}

func (d *declarations) requirements(root, src string, extras map[string][]object) (map[string]string, error) {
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
		if err = yaml.Unmarshal(data, &required); err != nil {
			var dep dependencies
			dec := yaml.NewDecoder(bytes.NewReader(data))
			dec.KnownFields(true)
			if err = dec.Decode(&dep); err != nil || dep.Schema != 2 || len(dep.Grants) == 0 {
				return nil, fmt.Errorf("invalid requirements in %s: %v", p, err)
			}
			required = dep.Grants
			for _, v := range dep.Receivers {
				t := maps.Clone(v)
				delete(t, "phases")
				phases, _ := v["phases"].([]any)
				if len(phases) == 0 || len(phases) > 2 || slices.ContainsFunc(phases, func(x any) bool { return x != "install" && x != "upgrade" }) || len(phases) == 2 && phases[0] == phases[1] {
					return nil, fmt.Errorf("invalid receiver phases in %s", p)
				}
				if _, err = d.target(t); err != nil {
					return nil, fmt.Errorf("invalid required receiver in %s: %w", p, err)
				}
			}
			if len(dep.Receivers) > 0 {
				extras["AppCapabilitySet/"+slices.Sorted(maps.Keys(required))[0]] = dep.Receivers
			}
		}
		if len(required) == 0 {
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
	d, err := loadDeclarations(src)
	if err != nil {
		return nil, err
	}
	extras := map[string][]object{}
	core, err := d.requirements(root, src, extras)
	if err != nil {
		return nil, err
	}
	b := bundle{objects: map[string]object{}, capabilities: map[string]map[string]object{}}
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
		identity := child(spec, "target")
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
			identity = child(system, "source")
			if err = d.source(identity); err != nil || len(system) != 3 {
				return nil, fmt.Errorf("invalid system source for %s: %v", key, err)
			}
			seen := map[string]bool{}
			for _, value := range caps {
				name, _ := value.(string)
				if available[name] == nil {
					return nil, fmt.Errorf("unknown capability %v in %s targeting %s", value, key, target)
				}
				if seen[name] || !eligible(available[name], identity) {
					return nil, fmt.Errorf("duplicate or ineligible capability %s in %s", name, key)
				}
				seen[name] = true
			}
		} else {
			listener, err := d.target(identity)
			if err != nil || len(spec) != 2 {
				return nil, fmt.Errorf("invalid receiver for %s: %v", key, err)
			}
			for _, cap := range b.capabilities[strings.TrimPrefix(key, "AppCapabilitySet/")] {
				if err = d.capability(listener, cap); err != nil {
					return nil, fmt.Errorf("%s: %w", key, err)
				}
			}
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return nil, err
		}
		entry := object{"hash": fmt.Sprintf("%x", sha256.Sum256(raw)), "core": core[key] != "", "schema": 2}
		if child(identity, "workloadRef")["kind"] == "DaemonSet" {
			entry["daemonNamespace"] = identity["namespace"]
		}
		if extra := extras[key]; len(extra) > 0 {
			data, err := json.Marshal(extra)
			if err != nil {
				return nil, err
			}
			entry["receivers"] = string(data)
		}
		result[key] = object{"entry": entry, "object": obj}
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
		if obj["apiVersion"] != "access.olares.io/v1alpha1" || len(obj) != 4 || len(meta) != 2 || !dns(name) || meta["namespace"] != "os-app-access" || len(spec) == 0 || kind != "AppCapabilitySet" && kind != "AppAccessPolicy" {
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
			seen := map[string]object{}
			for _, v := range caps {
				cap, _ := v.(object)
				n, _ := cap["name"].(string)
				if len(n) > 63 || len(validation.IsDNS1035Label(n)) != 0 || seen[n] != nil {
					return fmt.Errorf("invalid or duplicate capability in %s", key)
				}
				seen[n] = cap
				if _, ok := cap["pathType"]; !ok {
					cap["pathType"] = "Exact"
				}
			}
			b.capabilities[name] = seen
		}
		b.objects[key] = obj
	}
}
