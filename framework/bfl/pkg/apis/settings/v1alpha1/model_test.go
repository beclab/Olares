package v1alpha1

import (
	"bytes"
	"encoding/json"
	"os"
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

func TestActivationProxyAdmissionContract(t *testing.T) {
	t.Setenv("L4_PROXY_IMAGE", "beclab/l4-bfl-proxy@sha256:"+strings.Repeat("a", 64))
	want, err := os.ReadFile("../../../../../../cli/pkg/bootstrap/trafficpolicy/testdata/activation-proxy.json")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := json.MarshalIndent(NewL4ProxyDeploymentApplyConfiguration("os-network", "os-network-internal", 443), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(want), actual) {
		t.Fatal("BFL deployment differs from the installer's activation admission fixture")
	}
}
