package audiobroker

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	brokerprotocol "github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
	deviceaccessticket "github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/ticket"
)

const (
	discoveryCommandTimeout     = 10 * time.Second
	discoveryCommandOutputLimit = 8 << 20
	// discoveryDebounce coalesces the burst of BlueZ and sound server events
	// that accompanies a single connection into one discovery.
	discoveryDebounce = 250 * time.Millisecond
	// snapshotHeartbeatInterval keeps GeneratedAt well inside the device
	// plugin's 30s staleness window between event-driven discoveries.
	snapshotHeartbeatInterval = 10 * time.Second
	profileActivationTimeout  = 5 * time.Second
	profileActivationPoll     = 100 * time.Millisecond
)

type Config struct {
	RuntimeDir    string
	Output        string
	ControlSocket string
	AgentSocket   string
	PublicKeyPath string
	Interval      time.Duration
	HostUID       uint32
	HostGID       uint32
	HostGroups    []uint32
	HostUser      string
	HostHome      string
}

type endpointStore struct {
	mu        sync.RWMutex
	endpoints []brokerprotocol.Endpoint
}

func (s *endpointStore) replace(endpoints []brokerprotocol.Endpoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endpoints = append([]brokerprotocol.Endpoint(nil), endpoints...)
}

func (s *endpointStore) snapshot() []brokerprotocol.Endpoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]brokerprotocol.Endpoint(nil), s.endpoints...)
}

// ConfigFromEnv preserves the standalone broker's public configuration while
// allowing olaresd to discover the host audio user when AUDIO_HOST_UID is not
// explicitly configured.
func ConfigFromEnv() (Config, error) {
	uid := os.Getenv("AUDIO_HOST_UID")
	if uid == "" {
		uid = discoverAudioUID()
	}
	if uid == "" {
		uid = "1000"
	}
	parsedUID, err := strconv.ParseUint(uid, 10, 32)
	if err != nil {
		return Config{}, fmt.Errorf("invalid AUDIO_HOST_UID %q: %w", uid, err)
	}

	identity, identityErr := user.LookupId(uid)
	gid := envOrDefault("AUDIO_HOST_GID", uid)
	hostUser, hostHome := "", ""
	var groups []uint32
	if identityErr == nil {
		hostUser, hostHome = identity.Username, identity.HomeDir
		if os.Getenv("AUDIO_HOST_GID") == "" {
			gid = identity.Gid
		}
		if groupIDs, groupErr := identity.GroupIds(); groupErr == nil {
			for _, groupID := range groupIDs {
				parsed, parseErr := strconv.ParseUint(groupID, 10, 32)
				if parseErr == nil {
					groups = append(groups, uint32(parsed))
				}
			}
		}
	}
	parsedGID, err := strconv.ParseUint(gid, 10, 32)
	if err != nil {
		return Config{}, fmt.Errorf("invalid AUDIO_HOST_GID %q: %w", gid, err)
	}
	// Discovery follows BlueZ and sound server events; the interval is only a
	// resync that bounds a missed event.
	interval, err := time.ParseDuration(envOrDefault("AUDIO_BROKER_INTERVAL", "1m"))
	if err != nil || interval <= 0 {
		return Config{}, fmt.Errorf("invalid AUDIO_BROKER_INTERVAL %q", os.Getenv("AUDIO_BROKER_INTERVAL"))
	}

	return Config{
		RuntimeDir:    "/run/user/" + uid,
		Output:        envOrDefault("AUDIO_BROKER_OUTPUT", "/run/olares-audio-broker/endpoints.json"),
		ControlSocket: envOrDefault("AUDIO_BROKER_CONTROL_SOCKET", "/run/olares-audio-broker/control.sock"),
		AgentSocket:   envOrDefault("AUDIO_BROKER_AGENT_SOCKET", "/run/olares-device-access/agent.sock"),
		PublicKeyPath: envOrDefault("AUDIO_BROKER_PUBLIC_KEY", "/run/olares-device-access/ticket-signing.pub"),
		Interval:      interval,
		HostUID:       uint32(parsedUID),
		HostGID:       uint32(parsedGID),
		HostGroups:    groups,
		HostUser:      hostUser,
		HostHome:      hostHome,
	}, nil
}

// Start attaches the broker to the olaresd lifecycle. Broker failures are
// retried independently and never terminate or stall the rest of olaresd.
func Start(ctx context.Context) error {
	cfg, err := ConfigFromEnv()
	if err != nil {
		return err
	}
	go func() {
		for ctx.Err() == nil {
			err := runBrokerTask("runtime", func() error { return Run(ctx, cfg) })
			if err != nil && ctx.Err() == nil {
				log.Printf("olares audio broker stopped: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
	return nil
}

func runBrokerTask(name string, task func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%s panic: %v\n%s", name, recovered, debug.Stack())
		}
	}()
	return task()
}

func startBrokerComponent(ctx context.Context, failures chan<- error, name string, task func() error) {
	go func() {
		err := runBrokerTask(name, task)
		if err == nil && ctx.Err() == nil {
			err = fmt.Errorf("%s stopped unexpectedly", name)
		}
		if err == nil || ctx.Err() != nil {
			return
		}
		select {
		case failures <- err:
		case <-ctx.Done():
		}
	}()
}

func Run(ctx context.Context, cfg Config) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	store := &endpointStore{}
	environment := audioEnvironment(cfg)
	bindingView := brokerprotocol.NewBindingView()
	componentFailures := make(chan error, 3)
	startBrokerComponent(ctx, componentFailures, "audio bindings watcher", func() error {
		bindingView.Follow(ctx, cfg.AgentSocket)
		return nil
	})
	server := &brokerprotocol.Server{
		SocketPath: cfg.ControlSocket,
		Endpoints:  store.snapshot,
		Streamer: brokerprotocol.CommandStreamer{
			Environment: environment,
			Configure: func(command *exec.Cmd) {
				configureAudioCommand(command, cfg)
			},
		},
		PublicKeyProvider: func() (ed25519.PublicKey, error) {
			return deviceaccessticket.LoadPublicKey(cfg.PublicKeyPath)
		},
		Bindings:  bindingView,
		ClockSkew: 5 * time.Second,
	}
	var profileActivationMu sync.Mutex
	server.ResolveTarget = func(resolveCtx context.Context, capability brokerprotocol.BluetoothAudioCapabilityAuthorization, direction string) (string, error) {
		profileActivationMu.Lock()
		defer profileActivationMu.Unlock()
		return activateEndpointTarget(resolveCtx, cfg, store, capability, direction)
	}

	startBrokerComponent(ctx, componentFailures, "audio broker server", func() error {
		return server.Serve(ctx)
	})

	triggers := make(chan struct{}, 1)
	notify := func() {
		select {
		case triggers <- struct{}{}:
		default:
		}
	}
	startBrokerComponent(ctx, componentFailures, "BlueZ watcher", func() error {
		watchBlueZ(ctx, notify)
		return nil
	})
	pulse := &pulseSubscription{cfg: cfg, environment: environment, notify: notify}
	defer pulse.stop()
	resync := time.NewTicker(cfg.Interval)
	defer resync.Stop()
	heartbeat := time.NewTicker(snapshotHeartbeatInterval)
	defer heartbeat.Stop()
	for {
		endpoints, bluetooth, err := reconcile(ctx, cfg)
		current := err == nil
		if err != nil {
			log.Printf("audio endpoint discovery failed: %v", err)
		} else {
			store.replace(endpoints)
			pulse.set(ctx, bluetooth)
		}
	wait:
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-componentFailures:
				return err
			case <-resync.C:
				break wait
			case <-triggers:
				if !sleepContext(ctx, discoveryDebounce) {
					return ctx.Err()
				}
				select {
				case <-triggers:
				default:
				}
				break wait
			case <-heartbeat.C:
				// Re-stamp the last successful discovery so readers keep trusting it;
				// after a failed discovery the snapshot is left to go stale.
				if current {
					if err := writeSnapshot(cfg, store.snapshot()); err != nil {
						log.Printf("refresh audio endpoint snapshot: %v", err)
					}
				}
			}
		}
	}
}

func activateEndpointTarget(ctx context.Context, cfg Config, store *endpointStore, capability brokerprotocol.BluetoothAudioCapabilityAuthorization, direction string) (string, error) {
	if target := brokerprotocol.EndpointTarget(store.snapshot(), capability, direction); target != "" {
		return target, nil
	}
	environment := audioEnvironment(cfg)
	cards, err := command(ctx, cfg, environment, "pactl", "-f", "json", "list", "cards")
	if err != nil {
		return "", fmt.Errorf("list audio card profiles: %w", err)
	}
	card, profile, err := brokerprotocol.PulseProfileForDirection(cards, capability.Address, direction)
	if err != nil {
		return "", err
	}
	if _, err := command(ctx, cfg, environment, "pactl", "set-card-profile", card, profile); err != nil {
		return "", fmt.Errorf("set %s profile %s: %w", direction, profile, err)
	}

	activationCtx, cancel := context.WithTimeout(ctx, profileActivationTimeout)
	defer cancel()
	for {
		endpoints, _, discoverErr := reconcile(activationCtx, cfg)
		if discoverErr == nil {
			store.replace(endpoints)
			if target := brokerprotocol.EndpointTarget(endpoints, capability, direction); target != "" {
				return target, nil
			}
		}
		if !sleepContext(activationCtx, profileActivationPoll) {
			if discoverErr != nil {
				return "", fmt.Errorf("wait for profile %s: %w", profile, discoverErr)
			}
			return "", fmt.Errorf("profile %s did not expose a %s endpoint within %s", profile, direction, profileActivationTimeout)
		}
	}
}

// reconcile reports whether BlueZ knows any peripheral. Without one no audio
// endpoint can match, so the sound server is not queried at all.
func reconcile(ctx context.Context, cfg Config) ([]brokerprotocol.Endpoint, bool, error) {
	tree, err := blueZObjectTree(ctx)
	if err != nil {
		return nil, false, err
	}
	adapters := brokerprotocol.BlueZAdapters(tree)
	if len(adapters) == 0 {
		return nil, false, writeSnapshot(cfg, nil)
	}
	endpoints, err := discoverEndpoints(ctx, cfg, adapters)
	if err != nil {
		return nil, true, err
	}
	return endpoints, true, writeSnapshot(cfg, endpoints)
}

func discoverEndpoints(ctx context.Context, cfg Config, adapters map[string]string) ([]brokerprotocol.Endpoint, error) {
	environment := audioEnvironment(cfg)
	var pipewireEndpoints, pulseEndpoints []brokerprotocol.Endpoint
	var err error
	if dump, commandErr := command(ctx, cfg, environment, "pw-dump"); commandErr == nil {
		_, wirePlumberErr := command(ctx, cfg, environment, "pgrep", "-x", "wireplumber")
		pipewireEndpoints, err = brokerprotocol.PipeWireEndpoints(dump, adapters, wirePlumberErr == nil)
		if err != nil {
			return nil, err
		}
	}
	cards, cardsErr := command(ctx, cfg, environment, "pactl", "-f", "json", "list", "cards")
	if cardsErr == nil {
		sources, _ := command(ctx, cfg, environment, "pactl", "-f", "json", "list", "sources")
		sinks, _ := command(ctx, cfg, environment, "pactl", "-f", "json", "list", "sinks")
		pulseEndpoints, err = brokerprotocol.PulseAudioEndpoints(cards, sources, sinks, adapters)
		if err != nil {
			return nil, err
		}
		pipewireEndpoints, err = brokerprotocol.AttachPulseTargets(pipewireEndpoints, cards, sources, sinks)
		if err != nil {
			return nil, err
		}
	}
	return brokerprotocol.SelectEndpoints(pipewireEndpoints, pulseEndpoints), nil
}

func writeSnapshot(cfg Config, endpoints []brokerprotocol.Endpoint) error {
	snapshot := brokerprotocol.Snapshot{SchemaVersion: 1, GeneratedAt: time.Now().UTC(), Endpoints: endpoints}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Output), 0o755); err != nil {
		return err
	}
	temporary := cfg.Output + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, cfg.Output)
}

func audioEnvironment(cfg Config) []string {
	overrides := map[string]string{
		"XDG_RUNTIME_DIR": cfg.RuntimeDir,
		"PULSE_SERVER":    "unix:" + cfg.RuntimeDir + "/pulse/native",
	}
	if cfg.HostHome != "" {
		overrides["HOME"] = cfg.HostHome
	}
	if cfg.HostUser != "" {
		overrides["USER"] = cfg.HostUser
		overrides["LOGNAME"] = cfg.HostUser
	}
	result := make([]string, 0, len(os.Environ())+len(overrides))
	for _, entry := range os.Environ() {
		name := entry
		if index := strings.IndexByte(entry, '='); index >= 0 {
			name = entry[:index]
		}
		if _, replaced := overrides[name]; !replaced {
			result = append(result, entry)
		}
	}
	for name, value := range overrides {
		result = append(result, name+"="+value)
	}
	return result
}

// command bounds each discovery call so a stalled BlueZ, PipeWire or
// PulseAudio cannot freeze endpoint reconciliation.
func command(ctx context.Context, cfg Config, environment []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	if environment != nil {
		cmd.Env = environment
	}
	configureAudioCommand(cmd, cfg)
	output, err := commandOutput(cmd, discoveryCommandOutputLimit)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%s timed out after %s", name, discoveryCommandTimeout)
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return output, nil
}

func commandOutput(command *exec.Cmd, limit int64) ([]byte, error) {
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	output, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	if int64(len(output)) > limit {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("command output exceeds %d bytes", limit)
	}
	if readErr != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, readErr
	}
	if err := command.Wait(); err != nil {
		return nil, err
	}
	return output, nil
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
