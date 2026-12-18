package terminus

import (
	"testing"

	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
)

type meshRuntime struct{ connector.Runtime }

func (meshRuntime) GetSystemInfo() connector.Systems {
	return &connector.SystemInfo{HostInfo: &connector.HostInfo{}}
}
func (meshRuntime) GetBaseDir() string { return "" }

func TestEarlyLinkerdRequiresTrafficPolicy(t *testing.T) {
	modules := GenerateTerminusComponentsModules(meshRuntime{}, nil)
	pipeline := cache.NewCache()
	for i, m := range modules {
		mesh, ok := m.(*InstallLinkerdModule)
		if !ok {
			continue
		}
		if _, ok := modules[i-1].(*InstallTrafficPolicyModule); !ok {
			t.Fatal("controller must precede linkerd")
		}
		if _, ok := modules[i+1].(*InstallOsSystemModule); !ok {
			t.Fatal("system charts must follow linkerd")
		}
		mesh.Init()
		a := mesh.Tasks[0].(*task.LocalTask).Action.(*InstallLinkerd)
		a.PipelineCache = pipeline
		if a.Execute(nil) == nil {
			t.Fatal("install without controller was allowed")
		}
		if RequireLinkerd(pipeline) == nil {
			t.Fatal("missing Linkerd readiness was accepted")
		}
		return
	}
	t.Fatal("linkerd missing from component installer")
}
