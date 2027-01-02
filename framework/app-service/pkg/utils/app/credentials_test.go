package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/stretchr/testify/require"
)

const credentialManifest = `olaresManifest.version: '0.12.0'
olaresManifest.type: app
apiVersion: 'v3'
metadata:
  name: player
  title: Player
  description: Player
  icon: https://example.com/icon.png
  version: 1.0.0
entrances:
  - name: player
    host: player
    port: 80
    title: Player
spec:
  requiredMemory: 64Mi
  limitedMemory: 128Mi
  requiredDisk: 1Mi
  requiredCpu: 10m
  limitedCpu: 100m
  supportArch: [amd64]
permission:
  serviceAccount: player
  credentials:
    - {name: video, kind: cookie, sites: [youtube.com], access: [read], reason: Download}
options:
  dependencies:
    - {name: olares, type: system, version: '>=1.12.9-0'}
`

func TestCredentialRequests(t *testing.T) {
	chart := func(t *testing.T, manifest string, translations map[string]string) string {
		dir := filepath.Join(t.TempDir(), "player")
		write := func(path, body string) {
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
		}
		write(filepath.Join(dir, "OlaresManifest.yaml"), manifest)
		for locale, body := range translations {
			write(filepath.Join(dir, "i18n", locale, "OlaresManifest.yaml"), body)
		}
		return dir
	}
	load := func(dir, source string) (*appcfg.ApplicationConfig, error) {
		cfg, _, err := getAppConfigFromConfigurationFile(&ConfigOptions{App: "player", RawAppName: "player", Owner: "alice", MarketSource: source}, dir)
		return cfg, err
	}

	cfg, err := load(chart(t, credentialManifest, map[string]string{
		"zh-CN": "permission:\n  credentials:\n    - {name: video, reason: 下载, sites: [x.com]}\n    - {name: unknown, reason: 其他}\n",
		"fr-FR": "metadata:\n  title: Lecteur\n",
	}), "upload")
	require.NoError(t, err)
	require.Equal(t, []appcfg.CredentialRequest{{
		Name: "video", Kind: "cookie", Sites: []string{"youtube.com"},
		Reason: map[string]string{"en-US": "Download", "zh-CN": "下载"},
	}}, cfg.Credentials)

	_, err = load(chart(t, credentialManifest, map[string]string{"zh-CN": "permission: ["}), "upload")
	require.ErrorContains(t, err, "zh-CN")

	shared := credentialManifest + "  shared: true\n"
	_, err = load(chart(t, shared, nil), "upload")
	require.ErrorContains(t, err, "official market")
	cfg, err = load(chart(t, shared, nil), "market.olares")
	require.NoError(t, err)
	require.Len(t, cfg.Credentials, 1)
}
