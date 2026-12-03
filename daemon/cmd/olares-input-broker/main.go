package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/beclab/Olares/framework/app-service/pkg/inputbroker"
)

func main() {
	count, err := strconv.Atoi(envOrDefault("INPUT_BROKER_SLOTS", "4"))
	if err != nil || count <= 0 {
		log.Fatalf("invalid INPUT_BROKER_SLOTS")
	}
	pool, err := inputbroker.NewPool(count, envOrDefault("INPUT_BROKER_RUNTIME_DIR", inputbroker.DefaultRuntimeDir))
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	resolver := inputbroker.FileResolver{Path: envOrDefault("INPUT_BROKER_ROUTES", inputbroker.DefaultRuntimeDir+"/routes.json")}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	broker := &inputbroker.Broker{Pool: pool, Resolver: resolver, Logger: log.Default()}
	if err := broker.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
