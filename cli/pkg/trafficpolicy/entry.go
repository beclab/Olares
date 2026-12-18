package trafficpolicy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/beclab/Olares/cli/pkg/manifest"
)

// Populate the complete set of immutable artifacts before any framework
// release is installed. Older wizards do not contain the entry channel.
func (r *Rollout) BindFramework(dir string, items manifest.InstallationManifest, images string) error {
	r.framework = nil
	r.platform = nil
	deploy := filepath.Join(dir, "os-framework", "templates", "deploy")
	var markers int
	for _, file := range []string{"entry-channel.yaml", "traffic-controller.yaml"} {
		info, err := os.Stat(filepath.Join(deploy, file))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("invalid traffic template %s", file)
		}
		markers++
	}
	if markers == 0 {
		return nil
	}
	if markers != 2 || r.uid == "" {
		return fmt.Errorf("incomplete traffic release")
	}
	pins := map[string]string{}
	var proxyTag string
	for _, repo := range []string{"app-service", "app-admission", "linkerd-pki-guardian", "bfl", "l4-bfl-proxy", "auth", "market-backend", "user-service", "integration-server", "files-server", "middleware-operator", "sys-event"} {
		ref, err := releaseReference(items, "beclab/"+repo, true)
		if err != nil {
			return err
		}
		image, err := resolveReleaseImage(ref, images, "beclab/"+repo)
		if err != nil {
			return err
		}
		pins[repo] = image
		if repo == "l4-bfl-proxy" && strings.HasPrefix(ref, "beclab/l4-bfl-proxy:") {
			proxyTag = ref
		}
	}
	// The 1.12.9 guardian cannot issue the L4 client and gateway certificates.
	if pins["linkerd-pki-guardian"] == "beclab/linkerd-pki-guardian@sha256:50b18ca1c8ee703e157cf530be9aae48a35198974203aca54c69622af66bf556" {
		return fmt.Errorf("release guardian does not support entry mTLS")
	}
	if pins["app-service"] != r.image {
		return fmt.Errorf("framework and policy controller images differ")
	}
	r.platform = map[string]any{"trafficMiddleware": map[string]any{"image": pins["middleware-operator"], "eventImage": pins["sys-event"]}}
	r.framework = map[string]any{
		"traffic":            map[string]any{"uid": string(r.uid), "image": r.image, "desktopRead": true, "bflAppList": true},
		"trafficAdmission":   map[string]any{"image": pins["app-admission"]},
		"trafficEntry":       map[string]any{"automatic": true, "listeners": true, "routes": true, "guardianImage": pins["linkerd-pki-guardian"], "bflImage": pins["bfl"], "proxyImage": pins["l4-bfl-proxy"], "proxyTag": proxyTag},
		"trafficDesktop":     map[string]any{"image": pins["user-service"], "marketOpen": true},
		"trafficIntegration": map[string]any{"image": pins["integration-server"], "filesImage": pins["files-server"]},
		"trafficMarketOpen":  map[string]any{"image": pins["market-backend"]},
		"trafficAuth":        map[string]any{"image": pins["auth"]},
	}
	return nil
}

func (r *Rollout) FrameworkValues() map[string]any { return r.framework }

func (r *Rollout) PlatformValues() map[string]any { return r.platform }
