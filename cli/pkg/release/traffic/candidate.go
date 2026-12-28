package traffic

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/beclab/Olares/cli/pkg/internal/meshimage"
)

// Keep each repository consistent across all release inputs.
var inputs = map[string][]string{
	"beclab/secret-vault":         {"framework/infisical/.olares/config/cluster/deploy/infisical_deploy.yaml"},
	"beclab/app-service":          {"framework/app-service/.olares/config/cluster/deploy/appservice_deploy.yaml"},
	"beclab/app-admission":        {"framework/app-service/.olares/config/cluster/deploy/appadmission_deploy.yaml"},
	"beclab/mesh-in-agent":        {"framework/app-service/.olares/Olares.yaml", "framework/app-service/.olares/config/cluster/deploy/appadmission_deploy.yaml"},
	"beclab/l4-bfl-proxy":         {"framework/l4-bfl-proxy/.olares/Olares.yaml"},
	"beclab/linkerd-pki-guardian": {"framework/app-gateway/.olares/Olares.yaml", "framework/app-gateway/.olares/config/linkerd/templates/linkerd-pki-guardian-deployment.yaml", "framework/app-gateway/.olares/config/linkerd/templates/linkerd-pki-init.yaml", "framework/app-gateway/.olares/config/linkerd/templates/linkerd-webhook-certgen.yaml"},
	"beclab/bfl":                  {"framework/bfl/.olares/config/launcher/templates/bfl_deploy.yaml"},
	"beclab/auth":                 {"framework/authelia/.olares/config/cluster/deploy/auth_backend_deploy.yaml"},
	"beclab/files-server":         {"framework/files/.olares/config/cluster/deploy/files_deploy.yaml"},
	"beclab/market-backend":       {"framework/market/.olares/config/cluster/deploy/market_deploy.yaml"},
	"beclab/user-service":         {"apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml"},
	"beclab/integration-server":   {"framework/integration/.olares/config/cluster/deploy/integration_deploy.yaml", "framework/integration/.olares/config/cluster/deploy/integration-native.yaml"},
	"beclab/sys-event":            {"platform/tapr/.olares/config/cluster/deploy/sys_event_deploy.yaml"},
	"beclab/middleware-operator":  {"platform/tapr/.olares/config/cluster/deploy/middleware_deploy.yaml"},
	"beclab/lldap":                {"platform/tapr/.olares/config/cluster/deploy/lldap-deployment.yaml"},
}

func RequiredImage(image string) bool {
	repo, _, _ := strings.Cut(strings.TrimPrefix(image, "docker.io/"), "@")
	repo, _, _ = strings.Cut(repo, ":")
	return inputs[repo] != nil || repo == "cr.l5d.io/linkerd/controller" || repo == "cr.l5d.io/linkerd/proxy" || repo == "envoyproxy/envoy"
}

// Read the actual build inputs. Never borrow an image from another checkout.
func Candidate(root string) (map[string]string, error) {
	pins := map[string]string{}
	for _, repo := range slices.Sorted(maps.Keys(inputs)) {
		for _, file := range inputs[repo] {
			data, err := os.ReadFile(filepath.Join(root, file))
			if err != nil {
				return nil, err
			}
			found := false
			for line := range strings.Lines(string(data)) {
				field := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
				key, value, _ := strings.Cut(field, ":")
				if key != "name" && key != "image" && key != "value" {
					continue
				}
				image := strings.Trim(strings.TrimSpace(value), "'\"")
				if !strings.HasPrefix(image, repo+"@") && !strings.HasPrefix(image, repo+":") {
					continue
				}
				if !meshimage.Valid(repo, image) {
					return nil, fmt.Errorf("invalid mesh image %s in %s", repo, file)
				}
				if old := pins[repo]; old != "" && old != image {
					return nil, fmt.Errorf("inconsistent mesh image %s in %s", repo, file)
				}
				pins[repo] = image
				found = true
			}
			if !found {
				return nil, fmt.Errorf("missing mesh image %s in %s", repo, file)
			}
		}
	}
	return pins, nil
}

func PackageRelease(root, dist string) error {
	pins, err := Candidate(root)
	if err != nil {
		return err
	}
	return packageChart(root, dist, pins)
}
