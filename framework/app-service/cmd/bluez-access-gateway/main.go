package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultHostBus         = "unix:path=/run/dbus/system_bus_socket"
	defaultProxyPath       = "/run/olares-bluez/system_bus_socket"
	defaultStatePath       = "/run/olares-bluez/.sequence"
	proxySocketWaitTimeout = 5 * time.Second
)

type config struct {
	Resources   []string
	Adapters    []string
	AgentSocket string
	TokenFile   string
	HostBus     string
	ProxyPath   string
	StatePath   string
}

type sessionEvent struct {
	Sequence    int64     `json:"sequence"`
	Operation   string    `json:"operation"`
	AdapterRef  string    `json:"adapterRef"`
	Adapter     string    `json:"adapter"`
	Address     string    `json:"address"`
	ObjectPath  string    `json:"objectPath"`
	RequestedAt time.Time `json:"requestedAt"`
}

var logCallPattern = regexp.MustCompile(`^C[0-9]+: -> org\.bluez call ([^ ]+) at ([^ ]+)$`)

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, cfg); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

func loadConfig() (config, error) {
	cfg := config{
		Resources:   splitCSV(os.Getenv("OLARES_BLUETOOTH_RESOURCES")),
		Adapters:    splitCSV(os.Getenv("OLARES_BLUETOOTH_ADAPTERS")),
		AgentSocket: envOrDefault("DEVICE_ACCESS_AGENT_SOCKET", "/run/olares-device-access/agent.sock"),
		TokenFile:   envOrDefault("DEVICE_ACCESS_TOKEN_FILE", "/var/run/secrets/olares-device-access/token"),
		HostBus:     envOrDefault("OLARES_BLUETOOTH_HOST_BUS", defaultHostBus),
		ProxyPath:   envOrDefault("OLARES_BLUETOOTH_PROXY_PATH", defaultProxyPath),
		StatePath:   envOrDefault("OLARES_BLUETOOTH_STATE_PATH", defaultStatePath),
	}
	if len(cfg.Resources) == 0 || len(cfg.Resources) != len(cfg.Adapters) {
		return config{}, errors.New("OLARES_BLUETOOTH_RESOURCES and OLARES_BLUETOOTH_ADAPTERS must be non-empty aligned lists")
	}
	if cfg.AgentSocket == "" || cfg.TokenFile == "" {
		return config{}, errors.New("DEVICE_ACCESS_AGENT_SOCKET and DEVICE_ACCESS_TOKEN_FILE are required")
	}
	return cfg, nil
}

func run(ctx context.Context, cfg config) error {
	if err := os.MkdirAll(filepath.Dir(cfg.ProxyPath), 0770); err != nil {
		return fmt.Errorf("create proxy directory: %w", err)
	}
	_ = os.Remove(cfg.ProxyPath)
	command := exec.CommandContext(ctx, "stdbuf", append([]string{"-oL", "xdg-dbus-proxy", cfg.HostBus, cfg.ProxyPath}, proxyPolicyArgs(cfg.Adapters)...)...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		return fmt.Errorf("start xdg-dbus-proxy: %w", err)
	}
	if err := makeProxySocketAccessible(ctx, cfg.ProxyPath, proxySocketWaitTimeout); err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return fmt.Errorf("prepare proxy socket: %w", err)
	}

	queue := newEventQueue()
	reporter := &eventReporter{
		queue:          queue,
		report:         func(ctx context.Context, event sessionEvent) error { return reportEvent(ctx, cfg, event) },
		initialBackoff: reportInitialBackoff,
		maximumBackoff: reportMaximumBackoff,
	}
	reporterCtx, stopReporter := context.WithCancel(ctx)
	reporterDone := make(chan struct{})
	go func() {
		defer close(reporterDone)
		reporter.Run(reporterCtx)
	}()
	// Pending events are not drained once the proxy is gone: the agent may be
	// unreachable, and the next gateway resumes from the persisted sequence.
	defer func() {
		stopReporter()
		<-reporterDone
		if pending := queue.Len(); pending > 0 {
			log.Printf("discarding %d unreported Bluetooth events", pending)
		}
	}()

	sequence := loadSequence(cfg.StatePath)
	adapterRefs := make(map[string]string, len(cfg.Adapters))
	for i, adapter := range cfg.Adapters {
		adapterRefs[adapter] = cfg.Resources[i]
	}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		fmt.Fprintln(os.Stdout, line)
		event, ok := eventFromProxyLog(line, adapterRefs)
		if !ok {
			continue
		}
		sequence++
		if err := saveSequence(cfg.StatePath, sequence); err != nil {
			_ = command.Process.Kill()
			return fmt.Errorf("persist event sequence: %w", err)
		}
		event.Sequence = sequence
		event.RequestedAt = time.Now().UTC()
		if !queue.Push(event) {
			log.Printf("drop Bluetooth %s event sequence %d: %d devices already have pending events", event.Operation, event.Sequence, maxPendingDevices)
		}
	}
	if err := scanner.Err(); err != nil {
		_ = command.Process.Kill()
		return fmt.Errorf("read xdg-dbus-proxy log: %w", err)
	}
	if err := command.Wait(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("xdg-dbus-proxy exited: %w", err)
	}
	return ctx.Err()
}

func makeProxySocketAccessible(ctx context.Context, path string, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		info, err := os.Stat(path)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSocket == 0 {
				return fmt.Errorf("%s is not a Unix socket", path)
			}
			if err := os.Chmod(path, 0o666); err != nil {
				return fmt.Errorf("chmod %s: %w", path, err)
			}
			return nil
		case !os.IsNotExist(err):
			return fmt.Errorf("stat %s: %w", path, err)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("timed out waiting for %s", path)
		case <-ticker.C:
		}
	}
}

func proxyPolicyArgs(adapters []string) []string {
	args := []string{
		"--filter",
		"--log",
		"--call=org.bluez=org.bluez.AgentManager1.RegisterAgent@/org/bluez",
		"--call=org.bluez=org.bluez.AgentManager1.UnregisterAgent@/org/bluez",
	}
	for _, adapter := range adapters {
		root := "/org/bluez/" + adapter
		args = append(args,
			"--call=org.bluez=org.freedesktop.DBus.ObjectManager.GetManagedObjects@/",
			"--call=org.bluez=org.freedesktop.DBus.Introspectable.Introspect@"+root+"/*",
			"--call=org.bluez=org.freedesktop.DBus.Properties.*@"+root+"/*",
			"--call=org.bluez=org.bluez.Adapter1.StartDiscovery@"+root,
			"--call=org.bluez=org.bluez.Adapter1.StopDiscovery@"+root,
			"--call=org.bluez=org.bluez.Adapter1.SetDiscoveryFilter@"+root,
			"--call=org.bluez=org.bluez.Adapter1.GetDiscoveryFilters@"+root,
			"--call=org.bluez=org.bluez.Device1.Pair@"+root+"/*",
			"--call=org.bluez=org.bluez.Device1.CancelPairing@"+root+"/*",
			"--call=org.bluez=org.bluez.Device1.Connect@"+root+"/*",
			"--call=org.bluez=org.bluez.Device1.Disconnect@"+root+"/*",
			"--broadcast=org.bluez=org.freedesktop.DBus.ObjectManager.*@/",
			"--broadcast=org.bluez=org.freedesktop.DBus.Properties.PropertiesChanged@"+root+"/*",
		)
	}
	// RemoveDevice is intentionally absent: xdg-dbus-proxy can filter its
	// adapter path but cannot constrain the Device object path carried in its
	// method body, which would allow deleting another application's pairing.
	return args
}

func eventFromProxyLog(line string, adapterRefs map[string]string) (sessionEvent, bool) {
	match := logCallPattern.FindStringSubmatch(strings.TrimSpace(line))
	if len(match) != 3 {
		return sessionEvent{}, false
	}
	operation := ""
	switch match[1] {
	case "org.bluez.Device1.Pair":
		operation = "pair"
	case "org.bluez.Device1.Connect":
		operation = "connect"
	case "org.bluez.Device1.Disconnect":
		operation = "disconnect"
	default:
		return sessionEvent{}, false
	}
	parts := strings.Split(strings.TrimPrefix(match[2], "/"), "/")
	if len(parts) != 4 || parts[0] != "org" || parts[1] != "bluez" || !strings.HasPrefix(parts[3], "dev_") {
		return sessionEvent{}, false
	}
	adapter := parts[2]
	adapterRef, allowed := adapterRefs[adapter]
	if !allowed {
		return sessionEvent{}, false
	}
	address := strings.ReplaceAll(strings.TrimPrefix(parts[3], "dev_"), "_", ":")
	return sessionEvent{Operation: operation, AdapterRef: adapterRef, Adapter: adapter, Address: address, ObjectPath: match[2]}, true
}

func reportEvent(ctx context.Context, cfg config, event sessionEvent) error {
	token, err := os.ReadFile(cfg.TokenFile)
	if err != nil {
		return fmt.Errorf("read rotated gateway token: %w", err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, reportRequestTimeout)
	defer cancel()
	return reportBluetoothSessionEvent(requestCtx, cfg.AgentSocket, strings.TrimSpace(string(token)), deviceAccessRequest{
		Sequence: event.Sequence, Action: event.Operation, AdapterRef: event.AdapterRef,
		Adapter: event.Adapter, Address: event.Address, ObjectPath: event.ObjectPath, RequestedAt: event.RequestedAt,
	})
}

func loadSequence(path string) int64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	value, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || value < 0 {
		return 0
	}
	return value
}

func saveSequence(path string, sequence int64) error {
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, []byte(strconv.FormatInt(sequence, 10)+"\n"), 0600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func splitCSV(value string) []string {
	var result []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
