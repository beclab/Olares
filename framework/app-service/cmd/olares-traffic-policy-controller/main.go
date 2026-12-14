package main

import (
	"context"
	"errors"
	"fmt"
	"k8s.io/klog/v2"
	"os"
	"time"

	"github.com/beclab/Olares/framework/app-service/controllers"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	routev1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/activation"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func run(ctx context.Context, cfg *rest.Config, probes string) error {
	return runWithSource(ctx, cfg, probes, func(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface) (policySource, error) {
		return platform.Open(ctx, kube, dc)
	})
}

type policySource interface{ Run(context.Context) error }

func runWithSource(ctx context.Context, cfg *rest.Config, probes string, open func(context.Context, kubernetes.Interface, dynamic.Interface) (policySource, error)) error {
	if err := routev1.AddToScheme(scheme.Scheme); err != nil {
		return err
	}
	if err := iam.AddToScheme(scheme.Scheme); err != nil {
		return err
	}
	if err := app.AddToScheme(scheme.Scheme); err != nil {
		return err
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	// One dynamic client inventories and publishes all enrolled mesh profiles.
	// Match the manager's bounded client budget during the initial tenant install.
	meshConfig := rest.CopyConfig(cfg)
	if meshConfig.QPS == 0 && meshConfig.RateLimiter == nil {
		meshConfig.QPS = 20
		meshConfig.Burst = 30
	}
	dc, err := dynamic.NewForConfig(meshConfig)
	if err != nil {
		return err
	}
	degraded := false
	for ctx.Err() == nil {
		if degraded {
			cleanup, stop := context.WithTimeout(ctx, 60*time.Second)
			err = errors.Join(trafficpolicy.WithdrawPlatform(cleanup, kube, dc), access.WithdrawOnly(cleanup, meshConfig, scheme.Scheme, os.Getenv("POD_UID")))
			if err == nil {
				if repairErr := platform.RepairSelection(cleanup, kube, dc); repairErr != nil {
					klog.Warningf("traffic selection repair pending: %v", repairErr)
				}
			}
			stop()
			if err != nil {
				klog.Warningf("traffic withdrawal pending: %v", err)
				if !waitForPolicyRetry(ctx) {
					return nil
				}
				continue
			}
		}
		store, err := open(ctx, kube, dc)
		if err == nil {
			err = serve(ctx, cfg, meshConfig, probes, kube, dc, store)
			if !errors.Is(err, errSelection) || ctx.Err() != nil {
				return err
			}
		}
		if os.Getenv(platform.RequiredEnv) != "true" {
			return fmt.Errorf("load platform traffic policy: %w", err)
		}
		klog.Warningf("traffic policy unavailable, withholding grants: %v", err)
		if degraded && !waitForPolicyRetry(ctx) {
			return nil
		}
		degraded = true
	}
	return nil
}

func waitForPolicyRetry(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(5 * time.Second):
		return true
	}
}

var errSelection = errors.New("traffic selection invalidated")

// Manager shutdown drains publishers and releases the readiness listener
// before the supervisor enters withdrawal mode. Never run both in parallel.
func serve(ctx context.Context, cfg, meshConfig *rest.Config, probes string, kube kubernetes.Interface, dc dynamic.Interface, store policySource) error {
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme.Scheme, Metrics: metrics.Options{BindAddress: "0"}, HealthProbeBindAddress: probes})
	if err != nil {
		return err
	}
	if err = mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		if err := store.Run(ctx); err != nil && ctx.Err() == nil {
			return errors.Join(errSelection, err)
		}
		return nil
	})); err != nil {
		return err
	}
	meshinagent.SetMeshControlPlaneReadyCheck(mesh.IsControlPlaneReady)
	controller := &controllers.NetworkPolicyReconciler{KubeClient: kube, DynamicClient: dc, RetireTenantProxy: os.Getenv("OLARES_TENANT_PROXY") == "retired"}
	if err := controller.SetupWithManager(mgr); err != nil {
		return err
	}
	if err := trafficpolicy.SetupWithManager(mgr, dc); err != nil {
		return err
	}
	// Use direct reads for optional APIs and authorization decisions. Waiting
	// for a CRD informer here would stall the namespace baseline on cold start.
	direct, err := client.New(meshConfig, client.Options{Scheme: scheme.Scheme, Mapper: mgr.GetRESTMapper()})
	if err != nil {
		return err
	}
	// The gateway and IAM APIs arrive after bootstrap. Neither optional informer
	// may block the namespace default-deny controller or the other's startup.
	for kind, start := range map[schema.GroupVersionKind]func() error{
		iam.SchemeGroupVersion.WithKind("User"): func() error {
			return (&controllers.MarketTenantReconciler{DirectAuth: controller.RetireTenantProxy}).SetupWithManager(mgr)
		},
		routev1.GroupVersion.WithKind("SharedRouteRegistry"): func() error { return routecontrol.SetupTrafficObservations(mgr, direct) },
	} {
		if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			_ = wait.PollUntilContextCancel(ctx, 10*time.Second, true, func(context.Context) (bool, error) {
				_, err := mgr.GetRESTMapper().RESTMapping(kind.GroupKind(), kind.Version)
				return err == nil, nil
			})
			if ctx.Err() != nil {
				return nil
			}
			return start()
		})); err != nil {
			return err
		}
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		return observation.Run(ctx, kube, dc, func(ctx context.Context, check, space string) error {
			return activation.TenantReadiness(ctx, direct, check, space)
		})
	})); err != nil {
		return err
	}
	if err := mgr.Add(transportWorker("mesh-receivers", direct, controller.SyncMeshReceivers)); err != nil {
		return err
	}
	if err := mgr.Add(transportWorker("access-default-approval", direct, access.SyncDefaultApprovals)); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		return access.RunCoordinator(ctx, cfg, mgr.GetScheme(), os.Getenv("POD_UID"))
	})); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("ready", healthz.Ping); err != nil {
		return err
	}
	return mgr.Start(ctx)
}

func main() {
	ctrl.SetLogger(zap.New())
	cfg, err := ctrl.GetConfig()
	if err == nil {
		err = run(ctrl.SetupSignalHandler(), cfg, ":8081")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
