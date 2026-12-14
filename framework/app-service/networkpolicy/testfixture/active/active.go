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
	merged := testfixture.Spec()
	if files != nil {
		merged["files"] = files
	}
	rev, _, err := platform.Compile(&unstructured.Unstructured{Object: map[string]any{"spec": merged}})
	if err != nil {
		panic(err)
	}
	rev.Activate()
}
