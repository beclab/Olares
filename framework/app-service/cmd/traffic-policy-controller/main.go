package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
)

func start(ctx context.Context, args []string, config func() (*rest.Config, error)) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: traffic-policy-controller")
	}
	id := network.Identity{
		Installation:    types.UID(os.Getenv("TRAFFIC_INSTALLATION_UID")),
		Account:         types.UID(os.Getenv("EXECUTOR_UID")),
		Revision:        os.Getenv("RELEASE_REVISION"),
		HelmInstaller:   os.Getenv("HELM_INSTALLER"),
		WizardNamespace: os.Getenv("WIZARD_NAMESPACE"),
		JWKS:            8444,
	}
	if id.Installation == "" || id.Account == "" || id.Revision == "" {
		return fmt.Errorf("missing installation identity")
	}
	if err := access.ValidateBuiltins(); err != nil {
		return fmt.Errorf("invalid Helm access catalog: %w", err)
	}
	cfg, err := config()
	if err != nil {
		return err
	}
	cfg.QPS = 60
	cfg.Burst = 120
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go projection.RunEnrolled(ctx, cfg, id.Installation, id.Account)
	return network.Run(ctx, cfg, id, ":8081")
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := start(ctx, os.Args[1:], rest.InClusterConfig); err != nil {
		klog.ErrorS(err, "Traffic policy controller stopped")
		os.Exit(1)
	}
}
