package download

import (
	"testing"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/module"
	"github.com/beclab/Olares/cli/pkg/core/pipeline"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/stretchr/testify/require"
)

func TestDownloadPipelinesUseOnlyLocalTasks(t *testing.T) {
	// A worker may still know its master after the temporary join key is gone.
	runtime := &common.KubeRuntime{Arg: &common.Argument{}}
	runtime.SetAllHosts([]connector.Host{
		&connector.BaseHost{Name: "worker"},
		&connector.BaseHost{Name: "master", PrivateKeyPath: "/run/join"},
	})

	for _, p := range []*pipeline.Pipeline{
		NewDownloadWizard(runtime, "", ""),
		NewDownloadPackage("installation.manifest", runtime),
		NewCheckDownload("installation.manifest", runtime),
	} {
		t.Run(p.Name, func(t *testing.T) {
			require.NotEmpty(t, p.Modules)
			for _, m := range p.Modules {
				m.Default(p.Runtime, nil, nil)
				m.AutoAssert()
				m.Init()
				tm, ok := m.(module.TaskModule)
				require.True(t, ok, "expected a task module, got %T", m)
				tasks := tm.GetTasks()
				require.NotEmpty(t, tasks)
				for _, step := range tasks {
					require.IsType(t, &task.LocalTask{}, step, "%s must run locally", step.GetName())
				}
			}
		})
	}
}
