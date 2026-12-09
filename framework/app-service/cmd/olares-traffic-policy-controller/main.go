package main

import (
	"context"
	"fmt"
	"os"

	"github.com/beclab/Olares/framework/app-service/controllers"
	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func run(ctx context.Context, cfg *rest.Config, probes string) error {
	if err := iam.AddToScheme(scheme.Scheme); err != nil {
		return err
	}
	if err := app.AddToScheme(scheme.Scheme); err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme.Scheme, Metrics: metrics.Options{BindAddress: "0"}, HealthProbeBindAddress: probes})
	if err != nil {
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
	direct, err := client.New(cfg, client.Options{Scheme: scheme.Scheme, Mapper: mgr.GetRESTMapper()})
	if err != nil {
		return err
	}
	if err := mgr.Add(transportWorker("mesh-receivers", direct, controller.SyncMeshReceivers)); err != nil {
		return err
	}
	if err := mgr.Add(transportWorker("access-transport", direct, access.SyncAccessTransports)); err != nil {
		return err
	}
	if err := mgr.Add(transportWorker("access-default-approval", direct, access.SyncDefaultApprovals)); err != nil {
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
