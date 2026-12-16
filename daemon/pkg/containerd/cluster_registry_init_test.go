package containerd

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRegistryBootstrapOnce(t *testing.T) {
	const cn, global, first = "https://mirrors.olares.cn", "https://mirrors.olares.com", "https://first.example"
	for _, tc := range []struct {
		domain       string
		before, want []string
	}{
		{"olares.cn", nil, []string{cn}},
		{"olares.com", []string{first}, []string{global, first}},
		{"olares.cn", []string{cn, first}, []string{cn, first}},
		{"Olares.CN.", []string{first, cn}, []string{first, cn}},
		{"olares.cn", []string{first, cn + "/"}, []string{first, cn + "/"}},
	} {
		t.Run(tc.domain, func(t *testing.T) {
			registryTestDirs(t)
			ctx, client := t.Context(), fake.NewSimpleClientset()
			if tc.before != nil {
				var src strings.Builder
				for _, ep := range tc.before {
					src.WriteString("[host.\"" + ep + "\"]\ncapabilities=['pull','resolve']\n")
				}
				if err := replaceRegistryHostsFile("docker.io", []byte(src.String())); err != nil {
					t.Fatal(err)
				}
			}
			initializeRegistries(t, client, tc.domain)
			d, err := DesiredMirrors(ctx, client)
			if err != nil || !slices.Equal(d.Configs["docker.io"].Endpoints, tc.want) {
				t.Fatal(d, err)
			}
			if err := ChangeClusterRegistry(ctx, client, "docker.io", []byte(`{"endpoint":[]}`), false); err != nil {
				t.Fatal(err)
			}
			if err := InitializeClusterRegistries(ctx, client, func() (string, error) { t.Fatal("read domain again"); return "", nil }); err != nil {
				t.Fatal(err)
			}
			d, err = DesiredMirrors(ctx, client)
			if err != nil || len(d.Configs["docker.io"].Endpoints) != 0 {
				t.Fatal("reseeded cleared endpoints", err)
			}
			if err := client.CoreV1().Secrets(mirrorNamespace).Delete(ctx, mirrorSecret, metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := InitializeClusterRegistries(ctx, client, func() (string, error) { return tc.domain, nil }); !errors.Is(err, errRegistryNotReady) {
				t.Fatal("reimported stale files after secret loss", err)
			}
		})
	}
}

func TestRegistryBootstrapRejectsPartialImport(t *testing.T) {
	registryTestDirs(t)
	ctx, client := t.Context(), fake.NewSimpleClientset()
	seed := func(domain string) error {
		return InitializeClusterRegistries(ctx, client, func() (string, error) { return domain, nil })
	}
	if err := seed(""); err == nil {
		t.Fatal("initialized without a domain")
	}
	if err := replaceRegistryHostsFile("a.example", []byte("server='https://a.example'\n")); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"invalid (sensitive", "[header]\nAuthorization=['Bearer sensitive']",
		"[header]\nAuthorization=['Basic sensitive']", "[host.\"https://user:sensitive@host\"]",
		"server=1", "host='sensitive'", "header='sensitive'", "skip_verify=1",
		"[host]\n'https://mirror.example'='sensitive'", "[host.'https://mirror.example']\nskip_verify='false'",
	} {
		if err := replaceRegistryHostsFile("b.example", []byte(raw)); err != nil {
			t.Fatal(err)
		}
		if err := seed("example.com"); err == nil || !strings.Contains(err.Error(), "b.example") || strings.Contains(err.Error(), "sensitive") {
			t.Fatal("unsafe migration error", err)
		}
		if _, _, err := readMirrorSet(ctx, client); !errors.Is(err, errRegistryNotReady) {
			t.Fatal("published partial import", err)
		}
	}
	if err := ChangeClusterRegistry(ctx, client, "a.example", []byte(`{"skip_verify":true}`), false); !errors.Is(err, errRegistryNotReady) {
		t.Fatal("early PUT skipped bootstrap", err)
	}
	if _, err := ReconcileClusterRegistries(ctx, client); !errors.Is(err, errRegistryNotReady) {
		t.Fatal(err)
	}
	if err := replaceRegistryHostsFile("b.example", []byte("server='http://b.example'\n[header]\nAuthorization=['Basic dTpw']")); err != nil {
		t.Fatal(err)
	}
	const systemName = "registry.tenant.example"
	if err := replaceRegistryHostsFile(systemName, []byte(zotHostsMarker+"server='http://10.0.0.1:5000'")); err != nil {
		t.Fatal(err)
	}
	if err := seed("example.com"); err != nil {
		t.Fatal(err)
	}
	view, err := DesiredMirrors(ctx, client)
	if err != nil || len(view.Configs) != 3 || view.Configs[systemName] != nil || !view.Configs["b.example"].HasAuth {
		t.Fatal("incorrect import", err)
	}
	all, err := ClusterRegistryConfigs(ctx, client)
	if err != nil || !all[systemName].ReadOnly {
		t.Fatal("missing read-only source", err)
	}
}

func TestRegistryDeleteBeforeFirstSync(t *testing.T) {
	registryTestDirs(t)
	ctx, client := t.Context(), fake.NewSimpleClientset()
	const src = "a.example"
	if err := replaceRegistryHostsFile(src, []byte("[header]\nAuthorization=['Basic dTpw']\n[host.'https://mirror.example']\n")); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(registryDir(src), "ca.pem")
	if err := os.WriteFile(ca, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	initializeRegistries(t, client, "olares.cn")
	if err := ChangeClusterRegistry(ctx, client, src, nil, true); err != nil {
		t.Fatal(err)
	}
	configs, err := ClusterRegistryConfigs(ctx, client)
	if err != nil || configs[src] != nil {
		t.Fatal("returned deleted configuration", err)
	}
	cfg, err := RegistryDefaults(src)
	if err != nil || cfg.HasAuth || len(cfg.Endpoints) != 0 {
		t.Fatal("stale defaults", err)
	}
	if st, err := CheckMirrors(ctx, client, src, false); err != nil || st.Errors[src] != "pending" {
		t.Fatal(st, err)
	}
	for range 2 {
		if st, err := CheckMirrors(ctx, client, src, true); err != nil || len(st.Errors) != 0 {
			t.Fatal(st, err)
		}
		if _, err := os.Stat(registryHostsPath(src)); !os.IsNotExist(err) {
			t.Fatal("file not removed")
		}
	}
	if _, err := os.Stat(ca); err != nil {
		t.Fatal(err)
	}
}
