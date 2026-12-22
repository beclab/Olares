package provider

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/l4-bfl-proxy/internal/ir"
	"github.com/beclab/l4-bfl-proxy/internal/message"
	"github.com/beclab/l4-bfl-proxy/internal/translator"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// customDomainJSON marshals a per-entrance customDomain settings blob.
func customDomainJSON(t *testing.T, m map[string]map[string]string) string {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal customDomain: %v", err)
	}
	return string(b)
}

func mustTestKeyPair(t *testing.T) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes}))
	return certPEM, keyPEM
}

func sharedApp(name, appid string, userSettings map[string]map[string]string) *appv1alpha1.Application {
	return &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{appv1alpha1.AppSharedLabel: appv1alpha1.AppSharedTrue},
		},
		Spec: appv1alpha1.ApplicationSpec{
			Name:         name,
			Appid:        appid,
			UserSettings: userSettings,
		},
	}
}

func nonSharedApp(name, appid, owner string, settings map[string]string) *appv1alpha1.Application {
	return &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: appv1alpha1.ApplicationSpec{
			Name:     name,
			Appid:    appid,
			Owner:    owner,
			Settings: settings,
		},
	}
}

func TestCustomDomainCertsForUser(t *testing.T) {
	certPEM, keyPEM := mustTestKeyPair(t)

	t.Run("shared app with domain+cert+key in user overlay yields one cert", func(t *testing.T) {
		app := sharedApp("ollamaclient", "ollama123", map[string]map[string]string{
			"myxzxcvb": {
				settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
					"ollamaclient": {
						settingsCustomDomainThirdPartyDomain: "www.app-test-mayuxing.cn",
						settingsCustomDomainCert:             certPEM,
						settingsCustomDomainKey:              keyPEM,
					},
				}),
			},
		})

		certs := customDomainCertsForUser("myxzxcvb", []*appv1alpha1.Application{app})
		if len(certs) != 1 {
			t.Fatalf("want 1 cert, got %d", len(certs))
		}
		if certs[0].Domain != "www.app-test-mayuxing.cn" {
			t.Errorf("domain = %q, want www.app-test-mayuxing.cn", certs[0].Domain)
		}
		if certs[0].CertData != certPEM || certs[0].KeyData != keyPEM {
			t.Errorf("cert/key mismatch")
		}
	})

	t.Run("shared app not configured by this user yields nothing", func(t *testing.T) {
		app := sharedApp("ollamaclient", "ollama123", map[string]map[string]string{
			"myxzxcvb": {
				settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
					"ollamaclient": {
						settingsCustomDomainThirdPartyDomain: "www.app-test-mayuxing.cn",
						settingsCustomDomainCert:             certPEM,
						settingsCustomDomainKey:              keyPEM,
					},
				}),
			},
		})

		// A different user viewing the same fanned-out shared app has no overlay.
		if certs := customDomainCertsForUser("myx05202", []*appv1alpha1.Application{app}); len(certs) != 0 {
			t.Fatalf("want 0 certs for user without overlay, got %d", len(certs))
		}
	})

	t.Run("empty third_party_domain yields nothing (orphaned-cert case)", func(t *testing.T) {
		app := sharedApp("ollamaclient", "ollama123", map[string]map[string]string{
			"myx05202": {
				settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
					"ollamaclient": {
						settingsCustomDomainThirdPartyDomain: "",
						settingsCustomDomainCert:             "",
						settingsCustomDomainKey:              "",
					},
				}),
			},
		})

		if certs := customDomainCertsForUser("myx05202", []*appv1alpha1.Application{app}); len(certs) != 0 {
			t.Fatalf("want 0 certs, got %d", len(certs))
		}
	})

	t.Run("domain set but cert not yet issued yields nothing", func(t *testing.T) {
		app := sharedApp("ollamaclient", "ollama123", map[string]map[string]string{
			"myxzxcvb": {
				settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
					"ollamaclient": {
						settingsCustomDomainThirdPartyDomain: "www.app-test-mayuxing.cn",
						settingsCustomDomainCert:             "",
						settingsCustomDomainKey:              "",
					},
				}),
			},
		})

		if certs := customDomainCertsForUser("myxzxcvb", []*appv1alpha1.Application{app}); len(certs) != 0 {
			t.Fatalf("want 0 certs, got %d", len(certs))
		}
	})

	t.Run("placeholder cert/key like test/test is skipped", func(t *testing.T) {
		app := nonSharedApp("qbittorrent", "qbittorrent", "olaresid", map[string]string{
			settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
				"qbittorrent-svc": {
					settingsCustomDomainThirdPartyDomain: "com.sd",
					settingsCustomDomainCert:             "test",
					settingsCustomDomainKey:              "test",
				},
			}),
		})

		if certs := customDomainCertsForUser("olaresid", []*appv1alpha1.Application{app}); len(certs) != 0 {
			t.Fatalf("want 0 certs for invalid PEM placeholder, got %d", len(certs))
		}
	})

	t.Run("non-shared app reads customDomain from Spec.Settings", func(t *testing.T) {
		app := nonSharedApp("vault", "vault123", "alice", map[string]string{
			settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
				"vault-frontend": {
					settingsCustomDomainThirdPartyDomain: "vault.example.com",
					settingsCustomDomainCert:             certPEM,
					settingsCustomDomainKey:              keyPEM,
				},
			}),
		})

		certs := customDomainCertsForUser("alice", []*appv1alpha1.Application{app})
		if len(certs) != 1 {
			t.Fatalf("want 1 cert, got %d", len(certs))
		}
		if certs[0].Domain != "vault.example.com" {
			t.Errorf("domain = %q, want vault.example.com", certs[0].Domain)
		}
	})

	t.Run("duplicate domain across entrances and apps is de-duped", func(t *testing.T) {
		app1 := sharedApp("app1", "app1id", map[string]map[string]string{
			"alice": {
				settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
					"e1": {
						settingsCustomDomainThirdPartyDomain: "dup.example.com",
						settingsCustomDomainCert:             certPEM,
						settingsCustomDomainKey:              keyPEM,
					},
					"e2": {
						settingsCustomDomainThirdPartyDomain: "dup.example.com",
						settingsCustomDomainCert:             certPEM,
						settingsCustomDomainKey:              keyPEM,
					},
				}),
			},
		})
		app2 := sharedApp("app2", "app2id", map[string]map[string]string{
			"alice": {
				settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
					"e1": {
						settingsCustomDomainThirdPartyDomain: "dup.example.com",
						settingsCustomDomainCert:             certPEM,
						settingsCustomDomainKey:              keyPEM,
					},
				}),
			},
		})

		certs := customDomainCertsForUser("alice", []*appv1alpha1.Application{app1, app2})
		if len(certs) != 1 {
			t.Fatalf("want 1 de-duped cert, got %d", len(certs))
		}
		if certs[0].Domain != "dup.example.com" {
			t.Errorf("domain = %q, want dup.example.com", certs[0].Domain)
		}
	})

	t.Run("multiple distinct domains are sorted by domain", func(t *testing.T) {
		app := sharedApp("multi", "multiid", map[string]map[string]string{
			"alice": {
				settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
					"e1": {
						settingsCustomDomainThirdPartyDomain: "b.example.com",
						settingsCustomDomainCert:             certPEM,
						settingsCustomDomainKey:              keyPEM,
					},
					"e2": {
						settingsCustomDomainThirdPartyDomain: "a.example.com",
						settingsCustomDomainCert:             certPEM,
						settingsCustomDomainKey:              keyPEM,
					},
				}),
			},
		})

		certs := customDomainCertsForUser("alice", []*appv1alpha1.Application{app})
		if len(certs) != 2 {
			t.Fatalf("want 2 certs, got %d", len(certs))
		}
		if certs[0].Domain != "a.example.com" || certs[1].Domain != "b.example.com" {
			t.Errorf("domains = %q,%q, want a.example.com,b.example.com", certs[0].Domain, certs[1].Domain)
		}
	})

	t.Run("valid domain kept when sibling entrance has invalid PEM", func(t *testing.T) {
		app := nonSharedApp("multi", "multi", "alice", map[string]string{
			settingsCustomDomain: customDomainJSON(t, map[string]map[string]string{
				"bad": {
					settingsCustomDomainThirdPartyDomain: "bad.example.com",
					settingsCustomDomainCert:             "test",
					settingsCustomDomainKey:              "test",
				},
				"good": {
					settingsCustomDomainThirdPartyDomain: "good.example.com",
					settingsCustomDomainCert:             certPEM,
					settingsCustomDomainKey:              keyPEM,
				},
			}),
		})

		certs := customDomainCertsForUser("alice", []*appv1alpha1.Application{app})
		if len(certs) != 1 {
			t.Fatalf("want 1 cert, got %d", len(certs))
		}
		if certs[0].Domain != "good.example.com" {
			t.Errorf("domain = %q, want good.example.com", certs[0].Domain)
		}
	})
}

func TestListApplicationDetails_NoImplicitHeadscalePublicApp(t *testing.T) {
	p := &Provider{}
	publicApps, _, _, _ := p.listApplicationDetails("alice", nil)
	if len(publicApps) != 0 {
		t.Fatalf("publicApps = %v, want empty", publicApps)
	}
}

func TestAddedDevEntranceKeepsApplicationRoute(t *testing.T) {
	const zone = "one.example.com"
	const namespace = "codex-one"
	app := nonSharedApp("codex", "ff9b1299", "one", map[string]string{})
	app.Spec.Namespace = namespace
	app.Spec.Entrances = []appv1alpha1.Entrance{
		{Name: "terminal", Host: "terminal", Port: 80, AuthLevel: "public"},
	}
	p := &Provider{}
	tr := translator.New(nil, nil, &translator.Config{SSLServerPort: 443, SSLProxyServerPort: 444})
	for _, tc := range []struct {
		name  string
		podIP string
	}{
		{name: "before"},
		{name: "added", podIP: "10.233.98.171"},
		{name: "removed"},
		{name: "reopened in another pod", podIP: "10.233.98.172"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantPrefixes := []string{"ff9b1299"}
			if tc.podIP == "" {
				delete(app.Spec.Settings, "addedEntrances")
			} else {
				added, err := json.Marshal([]appv1alpha1.Entrance{
					{Name: "dev-1455", Type: "dev", Host: tc.podIP, Port: 1455, AuthLevel: "public"},
				})
				require.NoError(t, err)
				app.Spec.Settings["addedEntrances"] = string(added)
				wantPrefixes = append(wantPrefixes, "ff9b1299-1455")
			}

			apps := []*appv1alpha1.Application{app}
			publicPrefixes, _, _, _ := p.listApplicationDetails("one", apps)
			require.Equal(t, wantPrefixes, publicPrefixes)
			user := &message.UserInfo{
				Name: "one", Namespace: "user-system-one", DenyAll: true,
				Apps: p.buildAppInfos("one", apps), ServerNameDomains: []string{zone},
				SSL: &message.SSLConfig{Zone: zone, CertData: "test"},
			}
			for _, prefix := range publicPrefixes {
				user.AllowedDomains = append(user.AllowedDomains, prefix+"."+zone)
			}
			xds := tr.Translate(&message.Resources{Users: []*message.UserInfo{user}})
			require.NotEmpty(t, xds.HTTPListeners)
			vhosts := map[string]*ir.VirtualHostIR{}
			for _, vh := range xds.HTTPListeners[0].VirtualHosts {
				vhosts[vh.Name] = vh
			}
			terminal := vhosts["app_one_codex_terminal"]
			require.NotNil(t, terminal)
			require.Equal(t, []string{"ff9b1299." + zone, "ff9b1299.one.olares.local"}, terminal.Domains)
			require.Empty(t, terminal.SourceCIDRs)
			require.Equal(t, "app_one_codex_terminal", terminal.Routes[0].Cluster)

			dev := vhosts["app_one_codex_dev-1455"]
			if tc.podIP == "" {
				require.Nil(t, dev)
				return
			}
			require.NotNil(t, dev)
			require.Equal(t, []string{"ff9b1299-1455." + zone, "ff9b1299-1455.one.olares.local"}, dev.Domains)
			require.Empty(t, dev.SourceCIDRs)
			require.Contains(t, xds.Clusters, &ir.ClusterIR{
				Name: dev.Routes[0].Cluster, Host: tc.podIP, Port: 1455,
			})
		})
	}
}
