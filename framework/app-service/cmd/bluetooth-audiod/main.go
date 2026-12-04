package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio/hostruntime"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/client/config"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	node := flag.String("node", os.Getenv("NODE_NAME"), "Kubernetes node name")
	remote := flag.String("pipewire-manager", os.Getenv("OLARES_PIPEWIRE_MANAGER"), "absolute path of the host PipeWire manager socket")
	flag.Parse()
	if *node == "" || !filepath.IsAbs(*remote) {
		log.Error("set the node name and an absolute PipeWire manager socket path")
		os.Exit(2)
	}

	scheme := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{corev1.AddToScheme, appsv1.AddToScheme, appv1alpha1.AddToScheme} {
		if err := register(scheme); err != nil {
			log.Error("register Kubernetes objects", "error", err)
			os.Exit(1)
		}
	}
	config, err := ctrlconfig.GetConfig()
	if err != nil {
		log.Error("configure Kubernetes client", "error", err)
		os.Exit(1)
	}
	config = rest.CopyConfig(config)
	config.Timeout = 5 * time.Second
	kube, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		log.Error("create Kubernetes client", "error", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	controller := hostruntime.Controller{Node: *node, PipeWire: *remote, Kube: kube, Log: log}
	if err := controller.Run(ctx); err != nil {
		log.Error("Bluetooth audio provider stopped", "error", err)
		os.Exit(1)
	}
}
