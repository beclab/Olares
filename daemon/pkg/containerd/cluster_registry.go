package containerd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sort"

	"github.com/gofiber/fiber/v2"
	"github.com/pelletier/go-toml"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const mirrorNamespace = "os-platform"
const mirrorSecret = "olares-containerd-mirrors"
const mirrorMarker = "# Managed by Olares cluster registry configuration\n"

var errRegistryNotReady = fiber.NewError(503, "cluster registry configuration is not initialized")

type mirrorSet map[string]map[string]json.RawMessage

func readMirrorSet(ctx context.Context, client kubernetes.Interface) (*corev1.Secret, mirrorSet, error) {
	secret, err := client.CoreV1().Secrets(mirrorNamespace).Get(ctx, mirrorSecret, metav1.GetOptions{})
	specs := mirrorSet{}
	if apierrors.IsNotFound(err) {
		return nil, nil, errRegistryNotReady
	}
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(secret.Data["mirrors.json"], &specs); err != nil || specs == nil {
		return nil, nil, errors.New("invalid cluster registry configuration")
	}
	return secret, specs, nil
}

func ClusterRegistryConfigs(ctx context.Context, client kubernetes.Interface) (map[string]*RegistryConfig, error) {
	_, specs, err := readMirrorSet(ctx, client)
	if err != nil {
		return nil, err
	}
	views, err := mirrorViews(ctx, specs)
	if err != nil {
		return nil, err
	}
	// Only system aliases have a separate source of truth.
	registryConfigMu.Lock()
	defer registryConfigMu.Unlock()
	err = visitRegistryFiles(func(name string, raw []byte) error {
		if !bytes.HasPrefix(raw, []byte(zotHostsMarker)) {
			return nil
		}
		cfg, err := readRegistryConfig(name)
		if err == nil {
			views[name] = cfg
		}
		return err
	})
	return views, err
}

func mirrorViews(ctx context.Context, specs mirrorSet) (map[string]*RegistryConfig, error) {
	views := map[string]*RegistryConfig{}
	for registry, fields := range specs {
		if fields == nil {
			continue
		}
		if err := validateRegistryName(registry); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		tree, _ := toml.Load("")
		data, err := applyRegistryPatch(ctx, registry, raw, tree, nil, false)
		if err != nil {
			return nil, err
		}
		mirrors, err := parseHostsTOMLMirrors(data)
		if err != nil {
			return nil, err
		}
		views[registry] = publicRegistryConfig(registryConfigView(registry, tree, mirrors))
	}
	return views, nil
}

// Configs omitted from the Secret have canonical defaults. Never return stale
// ordinary node settings while an update or a deletion is still in flight.
func RegistryDefaults(name string) (*RegistryConfig, error) {
	if err := validateRegistryName(name); err != nil {
		return nil, err
	}
	registryConfigMu.Lock()
	defer registryConfigMu.Unlock()
	raw, err := readMirrorFile(registryHostsPath(name))
	if err != nil {
		return nil, fiber.NewError(422, "cannot read registry file")
	}
	if bytes.HasPrefix(raw, []byte(zotHostsMarker)) {
		return readRegistryConfig(name)
	}
	return &RegistryConfig{Server: canonicalServer(name), Endpoints: []string{}}, nil
}

// MirrorDesired contains identifiers and public views. Passwords and tokens
// never leave the daemon through a node operation or a public response.
type MirrorDesired struct {
	Revision string
	Configs  map[string]*RegistryConfig
	Active   []string
	Deleted  []string
	Pending  map[string][]string
}

func DesiredMirrors(ctx context.Context, client kubernetes.Interface) (MirrorDesired, error) {
	secret, specs, err := readMirrorSet(ctx, client)
	var d MirrorDesired
	if err != nil {
		return d, err
	}
	d.Configs, err = mirrorViews(ctx, specs)
	if err != nil {
		return d, err
	}
	d.Revision = secret.ResourceVersion
	d.Pending, err = readPending(secret)
	if err != nil {
		return d, err
	}
	for name, fields := range specs {
		if fields == nil {
			d.Deleted = append(d.Deleted, name)
		} else {
			d.Active = append(d.Active, name)
		}
	}
	sort.Strings(d.Active)
	sort.Strings(d.Deleted)
	return d, nil
}

// Keep the outstanding node names separately so a later outage cannot
// resurrect every completed deletion.
func readPending(secret *corev1.Secret) (map[string][]string, error) {
	m := map[string][]string{}
	if raw := secret.Data["pending.json"]; len(raw) > 0 {
		if json.Unmarshal(raw, &m) != nil || m == nil {
			return nil, errors.New("invalid pending image source operations")
		}
	}
	return m, nil
}

// Record all deletion acknowledgements for a single observed revision together.
// The Secret update itself also checks resourceVersion against concurrent edits.
func AcknowledgeDeletions(ctx context.Context, client kubernetes.Interface, revision string, changes map[string][]string) error {
	secret, specs, err := readMirrorSet(ctx, client)
	if err != nil || secret.ResourceVersion != revision {
		return err
	}
	pending, err := readPending(secret)
	if err != nil {
		return err
	}
	changed := false
	for name, failed := range changes {
		if fields, ok := specs[name]; !ok || fields != nil {
			continue
		}
		if old, ok := pending[name]; !ok || !slices.Equal(old, failed) {
			pending[name] = failed
			changed = true
		}
	}
	if !changed {
		return nil
	}
	secret.Data["pending.json"], err = json.Marshal(pending)
	if err != nil {
		return err
	}
	_, err = client.CoreV1().Secrets(mirrorNamespace).Update(ctx, secret, metav1.UpdateOptions{})
	return err
}

// ChangeClusterRegistry commits desired fields before any per-node work. A
// disconnected node reads the same Secret when it rejoins. No password is sent
// in the fanout request or returned in the status response.
func ChangeClusterRegistry(ctx context.Context, client kubernetes.Interface, rawName string, body []byte, remove bool) error {
	registry, err := normalizeRegistryName(rawName)
	if err != nil {
		return err
	}
	// The node-pull aliases are provisioned separately and never become mirrors.
	if err := ensureRegistryNotZotManaged(registry); err != nil {
		return err
	}
	var patch map[string]json.RawMessage
	if !remove {
		if json.Unmarshal(body, &patch) != nil || patch == nil {
			return fiber.NewError(400, "registry settings must be a JSON object")
		}
		if len(patch) == 0 {
			return nil
		}
		for k := range patch {
			switch k {
			case "auth", "skip_verify", "server", "endpoint":
			default:
				return fiber.NewError(400, "unknown registry setting")
			}
		}
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		secret, specs, err := readMirrorSet(ctx, client)
		if err != nil {
			return err
		}
		if remove {
			if previous, found := specs[registry]; found && previous == nil {
				return nil
			}
			specs[registry] = nil
		} else {
			merged := specs[registry]
			if merged == nil {
				merged = defaultRegistryFields(registry)
			}
			for k, v := range patch {
				merged[k] = v
			}
			raw, err := json.Marshal(merged)
			if err != nil {
				return err
			}
			tree, _ := toml.Load("")
			verify := patch["auth"] != nil && string(patch["auth"]) != "null"
			if verify {
				tree, err = readRegistryTree(registry)
				if err != nil {
					return fiber.NewError(422, "could not read existing upstream TLS configuration")
				}
			}
			if _, err := applyRegistryPatch(ctx, registry, raw, tree, nil, verify); err != nil {
				return err
			}
			specs[registry] = merged
		}
		data, err := json.Marshal(specs)
		if err != nil {
			return err
		}
		secrets := client.CoreV1().Secrets(mirrorNamespace)
		pending, err := readPending(secret)
		if err != nil {
			return err
		}
		delete(pending, registry)
		secret.Data["pending.json"], err = json.Marshal(pending)
		if err != nil {
			return err
		}
		secret.Data["mirrors.json"] = data
		_, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
		return err
	})
}

type MirrorNodeStatus struct {
	Revision string            `json:"revision"`
	Errors   map[string]string `json:"errors,omitempty"`
}

func ReconcileClusterRegistries(ctx context.Context, client kubernetes.Interface) (MirrorNodeStatus, error) {
	return CheckMirrors(ctx, client, "", true)
}

// CheckMirrors compares each local file to the rendering of the current
// desired configuration. A read-only check never creates files.
// A targeted retry cannot write any other source, even if that source drifted.
func CheckMirrors(ctx context.Context, client kubernetes.Interface, only string, apply bool) (MirrorNodeStatus, error) {
	registryConfigMu.Lock()
	defer registryConfigMu.Unlock()
	secret, specs, err := readMirrorSet(ctx, client)
	if err != nil {
		return MirrorNodeStatus{}, err
	}
	result := MirrorNodeStatus{Errors: map[string]string{}, Revision: secret.ResourceVersion}
	if only != "" {
		if err := validateRegistryName(only); err != nil {
			return result, err
		}
		if _, ok := specs[only]; !ok && apply {
			return result, fiber.NewError(404, "unknown cluster image source")
		}
	}
	for name, fields := range specs {
		if only != "" && name != only {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := reconcileMirror(ctx, name, fields, apply); err != nil {
			// Parse errors and filesystem diagnostics can carry secrets.
			switch {
			case errors.Is(err, errMirrorPending):
				result.Errors[name] = "pending"
			case errors.Is(err, errReservedRegistry):
				result.Errors[name] = "conflict"
			default:
				result.Errors[name] = "failed"
			}
		}
	}
	return result, nil
}

var errReservedRegistry = errors.New("reserved system registry hostname")
var errMirrorPending = errors.New("image source not yet synchronized")

func readMirrorFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular registry file")
	}
	return os.ReadFile(path)
}

func reconcileMirror(ctx context.Context, name string, fields map[string]json.RawMessage, apply bool) error {
	if err := validateRegistryName(name); err != nil {
		return err
	}
	if _, err := os.Lstat(registryDir(name)); os.IsNotExist(err) {
		if fields == nil {
			return nil
		}
		if !apply {
			return errMirrorPending
		}
	}
	if apply && fields != nil {
		if err := os.MkdirAll(registryDir(name), 0755); err != nil {
			return err
		}
	}
	for _, dir := range []string{certsDDir, registryDir(name)} {
		if err := checkZotRegistryDir(dir); err != nil {
			return err
		}
	}
	path := registryHostsPath(name)
	current, err := readMirrorFile(path)
	if err != nil {
		return err
	}
	if bytes.HasPrefix(current, []byte(zotHostsMarker)) {
		return errReservedRegistry
	}
	if fields == nil {
		if current == nil {
			return nil
		}
		if !apply {
			return errMirrorPending
		}
		// Only the hosts file belongs to this source. Leave local CA/client
		// certificate files and other files in the directory alone.
		return os.Remove(path)
	}
	// All editable fields are supplied by the Secret, even when cleared.
	// Retain node-specific TLS files and options on retained mirror hosts.
	tree, err := toml.LoadBytes(current)
	if err != nil {
		return err
	}
	endpoints, err := parseHostsTOMLMirrors(current)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	rendered, err := applyRegistryPatch(ctx, name, raw, tree, endpoints, false)
	if err != nil {
		return err
	}
	wanted := append([]byte(mirrorMarker), rendered...)
	if bytes.Equal(current, wanted) {
		return nil
	}
	if !apply {
		return errMirrorPending
	}
	return replaceRegistryHostsFile(name, wanted)
}
