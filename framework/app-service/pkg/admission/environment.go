package admission

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/systemenv"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

// SyncEnvironment runs only the admission SystemEnv reconciler. It signals ready
// after cached resources have been reconciled successfully, then remains alive
// until shutdown. Reconcile errors use controller-runtime's normal queue retry.
func SyncEnvironment(ctx context.Context, config *rest.Config, ready chan<- struct{}) error {
	scheme := runtime.NewScheme()
	if err := sysv1alpha1.AddToScheme(scheme); err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(config, ctrl.Options{
		Scheme: scheme, LeaderElection: false, HealthProbeBindAddress: "0",
		Metrics: metricsserver.Options{BindAddress: "0"},
	})
	if err != nil {
		return err
	}
	reconciler := &systemenv.ProcessEnvController{Client: mgr.GetClient(), Scheme: scheme}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		return err
	}
	syncCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	managerErr := make(chan error, 1)
	go func() { managerErr <- mgr.Start(syncCtx) }()
	initialErr := make(chan error, 1)
	go func() {
		if !mgr.GetCache().WaitForCacheSync(syncCtx) {
			initialErr <- fmt.Errorf("SystemEnv cache did not synchronize")
			return
		}
		initialErr <- reconciler.WaitForSync(syncCtx)
	}()
	select {
	case err := <-managerErr:
		if err == nil && ctx.Err() == nil {
			return fmt.Errorf("SystemEnv manager stopped before initial sync")
		}
		return err
	case err := <-initialErr:
		if err != nil {
			cancel()
			<-managerErr
			return err
		}
	}
	close(ready)
	return <-managerErr
}
