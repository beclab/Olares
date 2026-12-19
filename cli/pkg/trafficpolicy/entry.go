package trafficpolicy

import (
	"fmt"
	"os"
	"path/filepath"
)

// Enable the framework cutover only when both of its templates are present.
func (r *Rollout) BindFramework(dir string) error {
	r.framework = false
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
	r.framework = true
	return nil
}

func (r *Rollout) HasFramework() bool { return r != nil && r.framework }

func (r *Rollout) PlatformValues() map[string]any {
	if !r.HasFramework() {
		return nil
	}
	return map[string]any{"trafficMiddleware": true}
}
