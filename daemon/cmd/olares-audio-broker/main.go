package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
)

type config struct {
	RuntimeDir       string
	Output           string
	ControlSocket    string
	AuthorizationURL string
	Interval         time.Duration
}

type endpointStore struct {
	mu        sync.RWMutex
	endpoints []audiobroker.Endpoint
}

func (s *endpointStore) replace(endpoints []audiobroker.Endpoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endpoints = append([]audiobroker.Endpoint(nil), endpoints...)
}

func (s *endpointStore) snapshot() []audiobroker.Endpoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]audiobroker.Endpoint(nil), s.endpoints...)
}

func main() {
	uid := envOrDefault("AUDIO_HOST_UID", "1000")
	if _, err := strconv.ParseUint(uid, 10, 32); err != nil {
		log.Fatalf("invalid AUDIO_HOST_UID: %v", err)
	}
	interval, err := time.ParseDuration(envOrDefault("AUDIO_BROKER_INTERVAL", "5s"))
	if err != nil || interval <= 0 {
		log.Fatalf("invalid AUDIO_BROKER_INTERVAL %q", os.Getenv("AUDIO_BROKER_INTERVAL"))
	}
	cfg := config{
		RuntimeDir:       "/run/user/" + uid,
		Output:           envOrDefault("AUDIO_BROKER_OUTPUT", "/run/olares-audio-broker/endpoints.json"),
		ControlSocket:    envOrDefault("AUDIO_BROKER_CONTROL_SOCKET", "/run/olares-audio-broker/control.sock"),
		AuthorizationURL: envOrDefault("AUDIO_BROKER_AUTHORIZATION_URL", "http://app-service.os-framework.svc:6755/app-service/internal/v1/bluetooth/audio-authorizations"),
		Interval:         interval,
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, cfg); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

func run(ctx context.Context, cfg config) error {
	store := &endpointStore{}
	environment := audioEnvironment(cfg)
	server := &audiobroker.Server{
		SocketPath: cfg.ControlSocket,
		Fetcher:    audiobroker.HTTPAuthorizationFetcher{URL: cfg.AuthorizationURL},
		Endpoints:  store.snapshot,
		Streamer:   audiobroker.CommandStreamer{Environment: environment},
	}
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.Serve(ctx) }()
	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()
	for {
		if endpoints, err := reconcile(ctx, cfg); err != nil {
			log.Printf("audio endpoint discovery failed: %v", err)
		} else {
			store.replace(endpoints)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-serverErrors:
			return err
		case <-ticker.C:
		}
	}
}

func reconcile(ctx context.Context, cfg config) ([]audiobroker.Endpoint, error) {
	tree, err := command(ctx, nil, "busctl", "--system", "tree", "--list", "org.bluez")
	if err != nil {
		return nil, err
	}
	adapters := audiobroker.BlueZAdapters(string(tree))
	environment := audioEnvironment(cfg)

	var pipewireEndpoints, pulseEndpoints []audiobroker.Endpoint
	if dump, commandErr := command(ctx, environment, "pw-dump"); commandErr == nil {
		_, wirePlumberErr := command(ctx, environment, "pgrep", "-x", "wireplumber")
		pipewireEndpoints, err = audiobroker.PipeWireEndpoints(dump, adapters, wirePlumberErr == nil)
		if err != nil {
			return nil, err
		}
	}
	cards, cardsErr := command(ctx, environment, "pactl", "-f", "json", "list", "cards")
	if cardsErr == nil {
		sources, _ := command(ctx, environment, "pactl", "-f", "json", "list", "sources")
		sinks, _ := command(ctx, environment, "pactl", "-f", "json", "list", "sinks")
		pulseEndpoints, err = audiobroker.PulseAudioEndpoints(cards, sources, sinks, adapters)
		if err != nil {
			return nil, err
		}
		pipewireEndpoints, err = audiobroker.AttachPulseTargets(pipewireEndpoints, sources, sinks)
		if err != nil {
			return nil, err
		}
	}
	endpoints := audiobroker.SelectEndpoints(pipewireEndpoints, pulseEndpoints)
	snapshot := audiobroker.Snapshot{SchemaVersion: 1, Endpoints: endpoints}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Output), 0755); err != nil {
		return nil, err
	}
	temporary := cfg.Output + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0644); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary, cfg.Output); err != nil {
		return nil, err
	}
	return endpoints, nil
}

func audioEnvironment(cfg config) []string {
	return append(os.Environ(), "XDG_RUNTIME_DIR="+cfg.RuntimeDir, "PULSE_SERVER=unix:"+cfg.RuntimeDir+"/pulse/native")
}

func command(ctx context.Context, environment []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if environment != nil {
		cmd.Env = environment
	}
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return output, nil
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
