package main

import (
	"context"
	"log"
	"os/signal"
	"syscall"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway/sharedreceiver"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := sharedreceiver.RunReceiver(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
