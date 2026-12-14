// Package testfixture loads real Wizard CRs for tests only. No controller
// or installer imports this package or depends on a source checkout.
package testfixture

import (
	"fmt"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"os"
	"path/filepath"
	"strings"
)

func Parts() (map[string]map[string]any, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	for {
		release := filepath.Join(dir, "build/base-package/wizard/config/traffic-policy/services")
		entries, err := os.ReadDir(release)
		if err == nil {
			parts := map[string]map[string]any{}
			for _, e := range entries {
				id, ok := strings.CutSuffix(e.Name(), ".yaml")
				if !ok {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(release, e.Name()))
				if err != nil {
					return nil, err
				}
				obj := &unstructured.Unstructured{}
				if err = obj.UnmarshalJSON(raw); err != nil {
					return nil, err
				}
				spec, _ := obj.Object["spec"].(map[string]any)
				if spec["service"] != id {
					return nil, fmt.Errorf("wrong service %s", id)
				}
				parts[id] = spec
			}
			return parts, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, fmt.Errorf("Wizard release not found: %w", err)
		}
		dir = parent
	}
}
