package containerd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/pelletier/go-toml"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// The marker has no configuration or credentials. It survives accidental
// deletion of the Secret, so a stale disk snapshot cannot become authoritative.
const mirrorInitMarker = "olares-containerd-mirrors-initialized"

// InitializeClusterRegistries runs only on the master. The domain is needed
// only for the first import. A restart must never seed a deleted mirror again.
func InitializeClusterRegistries(ctx context.Context, client kubernetes.Interface, domain func() (string, error)) error {
	markers := client.CoreV1().ConfigMaps(mirrorNamespace)
	_, err := markers.Get(ctx, mirrorInitMarker, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	initialized := err == nil
	_, _, err = readMirrorSet(ctx, client)
	if initialized || (err != nil && !errors.Is(err, errRegistryNotReady)) {
		return err
	}
	if errors.Is(err, errRegistryNotReady) {
		name, err := domain()
		if err != nil {
			return err
		}
		specs, err := importRegistries(ctx, name)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(specs)
		if err != nil {
			return err
		}
		// Create, never upsert. A concurrent initialization or API update wins.
		_, err = client.CoreV1().Secrets(mirrorNamespace).Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: mirrorSecret},
			Data:       map[string][]byte{"mirrors.json": raw},
		}, metav1.CreateOptions{})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
	}
	// A crash after creating the Secret only leaves this step to retry.
	_, err = markers.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: mirrorInitMarker},
		Data:       map[string]string{"version": "1"},
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

func importRegistries(ctx context.Context, domain string) (mirrorSet, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" {
		return nil, errors.New("waiting for Terminus domainName")
	}
	mirror := "https://mirrors.olares.com"
	if strings.HasSuffix(domain, ".cn") {
		mirror = "https://mirrors.olares.cn"
	}
	registryConfigMu.Lock()
	defer registryConfigMu.Unlock()
	specs := mirrorSet{}
	err := visitRegistryFiles(func(name string, raw []byte) error {
		if bytes.HasPrefix(raw, []byte(zotHostsMarker)) {
			return nil
		}
		fields, err := importRegistry(ctx, name, raw)
		if err != nil {
			return fmt.Errorf("import registry %s: %w", name, err)
		}
		specs[name] = fields
		return nil
	})
	if err != nil {
		return nil, err
	}
	hub := specs[DefaultRegistryName]
	if hub == nil {
		hub = defaultRegistryFields(DefaultRegistryName)
		specs[DefaultRegistryName] = hub
	}
	var endpoints []string
	if err := json.Unmarshal(hub["endpoint"], &endpoints); err != nil {
		return nil, err
	}
	for _, ep := range endpoints {
		if strings.EqualFold(strings.TrimSuffix(ep, "/"), mirror) {
			return specs, nil
		}
	}
	hub["endpoint"], _ = json.Marshal(append([]string{mirror}, endpoints...))
	return specs, nil
}

// Never put parser diagnostics or raw authorization headers into a log.
func importRegistry(ctx context.Context, name string, raw []byte) (map[string]json.RawMessage, error) {
	tree, err := toml.LoadBytes(raw)
	if err != nil {
		return nil, errors.New("invalid hosts.toml")
	}
	// registryConfigView defaults absent fields for reads. During migration
	// a present field of the wrong type must never become a default.
	if _, ok := tree.Get("server").(string); tree.Has("server") && !ok {
		return nil, errors.New("invalid server")
	}
	if _, ok := tree.Get("host").(*toml.Tree); tree.Has("host") && !ok {
		return nil, errors.New("invalid host table")
	}
	endpoints, err := parseHostsTOMLMirrors(raw)
	if err != nil {
		return nil, errors.New("invalid mirror settings")
	}
	if err := validateImportedHost(tree); err != nil {
		return nil, err
	}
	for _, endpoint := range endpoints {
		entry, _ := tree.GetPath([]string{"host", endpoint}).(*toml.Tree)
		if err := validateImportedHost(entry); err != nil {
			return nil, err
		}
	}
	view := registryConfigView(name, tree, endpoints)
	var auth *RegistryAuth
	if view.HasAuth {
		header := savedHeader(tree)
		if host, ok := tree.GetPath([]string{"host", view.Server}).(*toml.Tree); ok && host.HasPath([]string{"header", "Authorization"}) {
			header = savedHeader(host)
		}
		username, password, ok := (&http.Request{Header: http.Header{"Authorization": {header}}}).BasicAuth()
		if !ok {
			return nil, errors.New("invalid or unsupported upstream authentication")
		}
		auth = &RegistryAuth{Username: username, Password: password}
	}
	fields := registryFields(view, auth)
	// Validate the complete snapshot before publishing any of it. No network
	// requests are needed to migrate credentials already used by containerd.
	if _, err := mirrorViews(ctx, mirrorSet{name: fields}); err != nil {
		return nil, fmt.Errorf("invalid registry settings: %w", err)
	}
	return fields, nil
}

func validateImportedHost(entry *toml.Tree) error {
	if entry == nil {
		return errors.New("invalid host entry")
	}
	if _, ok := entry.Get("skip_verify").(bool); entry.Has("skip_verify") && !ok {
		return errors.New("invalid skip_verify")
	}
	if _, ok := entry.Get("header").(*toml.Tree); entry.Has("header") && !ok {
		return errors.New("invalid header table")
	}
	return nil
}

func registryFields(view *RegistryConfig, auth *RegistryAuth) map[string]json.RawMessage {
	fields := map[string]json.RawMessage{}
	fields["server"], _ = json.Marshal(view.Server)
	fields["skip_verify"], _ = json.Marshal(view.SkipVerify)
	fields["endpoint"], _ = json.Marshal(view.Endpoints)
	fields["auth"], _ = json.Marshal(auth)
	return fields
}

func defaultRegistryFields(name string) map[string]json.RawMessage {
	return registryFields(&RegistryConfig{Server: canonicalServer(name), Endpoints: []string{}}, nil)
}

// Caller holds registryConfigMu. Ignore directories without a hosts.toml
// (e.g. CA files only) and the containerd _default namespace.
func visitRegistryFiles(visit func(string, []byte) error) error {
	if err := checkZotRegistryDir(certsDDir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	entries, err := os.ReadDir(certsDDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || validateRegistryName(name) != nil {
			continue
		}
		if err := checkZotRegistryDir(registryDir(name)); err != nil {
			return err
		}
		raw, err := readMirrorFile(registryHostsPath(name))
		if err != nil {
			return fmt.Errorf("read registry %s: %w", name, err)
		}
		if raw != nil {
			if err := visit(name, raw); err != nil {
				return err
			}
		}
	}
	return nil
}
