package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/admission"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

const (
	admissionListenAddress = ":8433"
	healthProbeBindAddress = ":6081"
)

func main() {
	klog.InitFlags(nil)
	flag.Parse()
	ctrl.SetLogger(zap.New())
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		klog.ErrorS(err, "app-admission failed")
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	config, err := ctrl.GetConfig()
	if err != nil {
		return err
	}

	ctx, stopProcess := context.WithCancel(ctx)
	defer stopProcess()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, appv1alpha1.AddToScheme, sysv1alpha1.AddToScheme, iamv1alpha2.AddToScheme, srr.AddToScheme} {
		if err := add(scheme); err != nil {
			return err
		}
	}
	c, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	automatic := os.Getenv("TRAFFIC_GUARD_UID") == "auto"
	if err := access.ResolveInstallation(ctx, c, "TRAFFIC_GUARD_UID"); err != nil {
		return err
	}
	if _, enabled := os.LookupEnv("TRAFFIC_GUARD_UID"); enabled {
		if err := access.ValidateBuiltins(); err != nil {
			return fmt.Errorf("invalid Helm access catalog: %w", err)
		}
	}
	initCtx, stopInit := context.WithTimeout(ctx, 60*time.Second)
	defer stopInit()
	// Run the dedicated environment manager for the process lifetime; wait for successful initial reconciles.
	envErr := make(chan error, 1)
	envReady := make(chan struct{})
	go func() { envErr <- admission.SyncEnvironment(ctx, config, envReady) }()
	select {
	case <-envReady:
	case err := <-envErr:
		if err == nil {
			err = fmt.Errorf("SystemEnv manager stopped during startup")
		}
		return err
	case <-initCtx.Done():
		return initCtx.Err()
	}
	h, err := admission.NewHandler(config, c)
	if err != nil {
		return err
	}
	s := &admission.Server{Address: admissionListenAddress, ProbeAddress: healthProbeBindAddress, CertFile: utils.EnvOrDefault("WEBHOOK_TLS_CERT", "/etc/certs/server.crt"), KeyFile: utils.EnvOrDefault("WEBHOOK_TLS_KEY", "/etc/certs/server.key"), Handler: admission.Routes(h), DrainDelay: 5 * time.Second}
	wh, err := webhook.New(config)
	if err != nil {
		return err
	}
	s.OnStarted = func(ctx context.Context) error {
		if err := admission.RegisterOnStart(ctx, wh.Register); err != nil {
			return err
		}
		if automatic {
			go wh.SyncAccess(ctx, c)
		}
		return nil
	}
	serverErr := make(chan error, 1)
	go func() { serverErr <- s.Run(ctx) }()
	select {
	case err := <-serverErr:
		stopProcess()
		envStopErr := <-envErr
		return errors.Join(err, envStopErr)
	case err := <-envErr:
		unexpected := ctx.Err() == nil
		stopProcess()
		serverStopErr := <-serverErr
		if unexpected && err == nil {
			err = fmt.Errorf("SystemEnv manager stopped unexpectedly")
		}
		return errors.Join(err, serverStopErr)
	}
}
