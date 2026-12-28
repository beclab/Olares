package upgrade

import (
	"context"
	"fmt"
	"time"

	"github.com/beclab/Olares/cli/pkg/clientset"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	"github.com/beclab/Olares/cli/pkg/terminus"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// waitUserPorts returns once Auth, the app service, Market and Files on every
// scheduled node run their updated, ready pods.
type waitUserPorts struct{ common.KubeAction }

func (w *waitUserPorts) Execute(rt connector.Runtime) error {
	if enabled, err := terminus.HasTrafficRelease(rt.GetInstallerDir()); err != nil || !enabled {
		return err
	}
	kube, err := clientset.NewKubeClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := kube.CtrlRuntime()
	ns := common.NamespaceOsFramework
	for _, check := range []struct {
		name string
		obj  client.Object
	}{
		{"authelia-backend", &appsv1.Deployment{}},
		{"market-deployment", &appsv1.Deployment{}},
		{systemcomponents.AppServiceName, &appsv1.StatefulSet{}},
		{"files", &appsv1.DaemonSet{}},
	} {
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: check.name}, check.obj); err != nil {
			return err
		}
		switch o := check.obj.(type) {
		case *appsv1.Deployment:
			err = systemcomponents.AssertDeploymentReady(o)
		case *appsv1.StatefulSet:
			err = systemcomponents.AssertStatefulSetReady(o)
		case *appsv1.DaemonSet:
			err = systemcomponents.AssertDaemonSetReady(o)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", check.name, err)
		}
	}
	return nil
}
