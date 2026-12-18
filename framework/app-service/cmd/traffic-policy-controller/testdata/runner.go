// Test adapter for the CLI module's isolated Helm test. Only the in-cluster
// transport is replaced. The application module owns the real reconcile loop.
package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"k8s.io/client-go/rest"
)

func main() {
	var input struct {
		Host     string
		CA       []byte
		Token    string
		Identity network.Identity
	}
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil || !strings.HasPrefix(input.Host, "https://127.0.0.1:") || input.Token == "" || len(input.CA) == 0 {
		log.Fatal("expected local envtest credentials")
	}
	cfg := &rest.Config{Host: input.Host, TLSClientConfig: rest.TLSClientConfig{CAData: input.CA}, BearerToken: input.Token, QPS: 60, Burst: 120}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	go projection.RunEnrolled(ctx, cfg, input.Identity.Installation, input.Identity.Account)
	if err := network.Run(ctx, cfg, input.Identity, os.Getenv("LOCAL_PROBE_ADDRESS")); err != nil {
		log.Fatal(err)
	}
}
