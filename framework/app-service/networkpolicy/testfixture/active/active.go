// Package active installs the Wizard revision for compiler unit tests.
// It is imported exclusively by external *_test packages.
package active

import (
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/testfixture"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func init() { Load(nil) }

// Load also lets a test select an explicitly enrolled Files listener.
func Load(files any) {
	parts, err := testfixture.Parts()
	if err != nil {
		panic(err)
	}
	merged := map[string]any{}
	for _, part := range parts {
		for family, value := range part["rules"].(map[string]any) {
			if prev, exists := merged[family]; exists {
				for k, v := range value.(map[string]any) {
					if _, duplicate := prev.(map[string]any)[k]; duplicate {
						panic("duplicate Wizard profile " + k)
					}
					prev.(map[string]any)[k] = v
				}
			} else {
				merged[family] = value
			}
		}
	}
	if files != nil {
		merged["files"] = files
	}
	rev, _, err := platform.Compile(&unstructured.Unstructured{Object: map[string]any{"spec": merged}})
	if err != nil {
		panic(err)
	}
	rev.Activate()
}
