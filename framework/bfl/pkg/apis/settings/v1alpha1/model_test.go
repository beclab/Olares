package v1alpha1

import (
	"strings"
	"testing"
)

func TestNewL4ProxyDeploymentUsesBundledImage(t *testing.T) {
	t.Setenv("L4_PROXY_IMAGE_NAME", "beclab/l4-bfl-proxy")
	t.Setenv("L4_PROXY_IMAGE_VERSION", "legacy")
	for _, image := range []string{"", "beclab/l4-bfl-proxy@sha256:" + strings.Repeat("d", 64)} {
		t.Setenv("L4_PROXY_IMAGE", image)
		want := image
		if want == "" {
			want = "beclab/l4-bfl-proxy:legacy"
		}
		deployment := NewL4ProxyDeploymentApplyConfiguration("os-network", "os-network-internal", 443)
		containers := deployment.Spec.Template.Spec.Containers
		if len(containers) != 1 || containers[0].Image == nil || *containers[0].Image != want {
			t.Fatalf("L4 Deployment does not use %q", want)
		}
	}
}
