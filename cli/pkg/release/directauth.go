package release

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// DirectAuthScript locates the image and chart contract shipped by the source checkout.
// Older Olares sources predate both the admission template and the staging script.
func DirectAuthScript(repo string) (string, error) {
	script := filepath.Join(repo, "build", "direct-auth-images.py")
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		return script, err
	}
	template := filepath.Join(repo, "framework/app-gateway/.olares/config/cluster/deploy/direct-auth-admission.yaml")
	if _, err := os.Stat(template); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return "", fmt.Errorf("direct Auth bundle is missing %s", script)
}

func RunDirectAuth(script string, args ...string) error {
	cmd := exec.Command("python3", append([]string{script}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("direct Auth %s: %w: %s", args[0], err, out)
	}
	return nil
}
