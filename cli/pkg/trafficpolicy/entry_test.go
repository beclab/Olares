package trafficpolicy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/manifest"
	"github.com/stretchr/testify/require"
)

func TestBindFrameworkPinsAllReceivers(t *testing.T) {
	dir := t.TempDir()
	deploy := filepath.Join(dir, "os-framework", "templates", "deploy")
	require.NoError(t, os.MkdirAll(deploy, 0700))
	items := manifest.InstallationManifest{}
	digest := "sha256:" + strings.Repeat("2", 64)
	var images string
	for _, x := range []string{"app-service", "app-admission", "market-backend", "user-service", "integration-server", "files-server", "middleware-operator", "sys-event", "auth", "bfl", "l4-bfl-proxy", "linkerd-pki-guardian"} {
		ref := "beclab/" + x + ":v1"
		if x == "linkerd-pki-guardian" {
			ref = "beclab/" + x + "@" + digest
		}
		item, err := manifest.ReadItem("image,images,images.mf,amd.tar.gz,amd-check,arm.tar.gz,arm-check," + ref)
		require.NoError(t, err)
		items[x] = item
		images += "docker.io/" + ref + " index " + digest + "\n"
	}
	r := Rollout{uid: "install", image: "beclab/app-service@" + digest}
	require.NoError(t, r.BindFramework(dir, items, images))
	require.Nil(t, r.FrameworkValues())
	require.Nil(t, r.PlatformValues())
	require.NoError(t, os.WriteFile(filepath.Join(deploy, "entry-channel.yaml"), []byte("entry"), 0600))
	require.Error(t, r.BindFramework(dir, items, images))
	require.NoError(t, os.WriteFile(filepath.Join(deploy, "traffic-controller.yaml"), []byte("rbac"), 0600))
	require.NoError(t, r.BindFramework(dir, items, images))
	require.Equal(t, "beclab/middleware-operator@"+digest, r.PlatformValues()["trafficMiddleware"].(map[string]any)["image"])
	require.Equal(t, "beclab/linkerd-pki-guardian@"+digest, r.FrameworkValues()["trafficEntry"].(map[string]any)["guardianImage"])
	require.Equal(t, "beclab/l4-bfl-proxy:v1", r.FrameworkValues()["trafficEntry"].(map[string]any)["proxyTag"])
	old := items["linkerd-pki-guardian"].ImageName
	legacy := "beclab/linkerd-pki-guardian@sha256:50b18ca1c8ee703e157cf530be9aae48a35198974203aca54c69622af66bf556"
	items["linkerd-pki-guardian"].ImageName = legacy
	require.ErrorContains(t, r.BindFramework(dir, items, images+"docker.io/"+legacy+" index "+strings.Split(legacy, "@")[1]+"\n"), "entry mTLS")
	require.Nil(t, r.FrameworkValues())
	require.Nil(t, r.PlatformValues())
	items["linkerd-pki-guardian"].ImageName = old
	for repo, x := range items {
		for _, arch := range []string{"amd64", "arm64"} {
			file := x.GetItemUrlForHost(arch)
			sum := file.Checksum
			file.Checksum = ""
			require.ErrorContains(t, r.BindFramework(dir, items, images), "checksum", "%s %s", repo, arch)
			require.Nil(t, r.FrameworkValues())
			require.Nil(t, r.PlatformValues())
			file.Checksum = sum
			require.NoError(t, r.BindFramework(dir, items, images))
		}
		delete(items, repo)
		require.Error(t, r.BindFramework(dir, items, images), repo)
		require.Nil(t, r.FrameworkValues())
		require.Nil(t, r.PlatformValues())
		items[repo] = x
	}
	require.Error(t, r.BindFramework(dir, items, strings.ReplaceAll(images, " index "+digest, " index sha256:"+strings.Repeat("a", 64))))
	r.image = "beclab/app-service@sha256:" + strings.Repeat("a", 64)
	require.Error(t, r.BindFramework(dir, items, images))
	require.Nil(t, r.FrameworkValues())
	require.Nil(t, r.PlatformValues())
}
