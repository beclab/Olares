package upgrade

import (
	"context"
	"time"

	"github.com/beclab/Olares/cli/pkg/clientset"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	"github.com/beclab/Olares/cli/pkg/terminus"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Wait for the workloads serving the new user ports before switching desktops.
type waitUserPorts struct{ common.KubeAction }

func (w *waitUserPorts) Execute(rt connector.Runtime) error {
	if enabled, err := terminus.HasTrafficRelease(w.PipelineCache, rt.GetInstallerDir()); err != nil || !enabled {
		return err
	}
	kube, err := clientset.NewKubeClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := client.NewNamespacedClient(kube.CtrlRuntime(), common.NamespaceOsFramework)
	checker := systemcomponents.NewChecker(systemcomponents.NewClientSource(c))
	return checker.Check(ctx, systemcomponents.UserEndpoints())
}
