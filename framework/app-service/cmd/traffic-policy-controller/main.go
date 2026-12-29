package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/controller"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

func start(ctx context.Context, args []string, config func() (*rest.Config, error)) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: traffic-policy-controller")
	}
	log.SetLogger(klog.NewKlogr())
	cfg, err := config()
	if err != nil {
		return err
	}
	return controller.Run(ctx, cfg, types.UID(os.Getenv("TRAFFIC_INSTALLATION_UID")), types.UID(os.Getenv("EXECUTOR_UID")))
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := start(ctx, os.Args[1:], rest.InClusterConfig); err != nil {
		klog.ErrorS(err, "Traffic policy controller stopped")
		os.Exit(1)
	}
}
