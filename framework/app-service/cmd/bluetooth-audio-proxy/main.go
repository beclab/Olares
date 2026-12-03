package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
)

const (
	// pulseStateResyncInterval only bounds a missed subscription event; source
	// state changes are normally observed through pactl subscribe.
	pulseStateResyncInterval = 5 * time.Second
	streamRestartDelay       = 100 * time.Millisecond
	streamRetryDelay         = time.Second
	pactlTimeout             = 5 * time.Second
	moduleRetryMinDelay      = 2 * time.Second
	moduleRetryMaxDelay      = time.Minute
)

var errPulseSourceStopped = errors.New("PulseAudio source stopped")

type config struct {
	BrokerSocket   string
	RuntimeDir     string
	AgentSocket    string
	AgentTokenFile string
}

type activeModule struct {
	index  string
	cancel context.CancelFunc
	fifo   string
}

type proxy struct {
	config  config
	server  string
	events  *pulseEvents
	mu      sync.Mutex
	modules map[string]activeModule
	desired map[string]audiobroker.BluetoothAudioCapabilityAuthorization
	// loadMu serializes module loads so a retry and a new snapshot do not
	// load the same capability twice. Revocation never waits for it.
	loadMu sync.Mutex
}

func main() {
	cfg := config{
		BrokerSocket:   envOrDefault("AUDIO_BROKER_SOCKET", "/run/olares-audio-broker/control.sock"),
		RuntimeDir:     envOrDefault("AUDIO_PROXY_RUNTIME_DIR", "/run/olares-audio"),
		AgentSocket:    envOrDefault("DEVICE_ACCESS_AGENT_SOCKET", "/run/olares-device-access/agent.sock"),
		AgentTokenFile: envOrDefault("DEVICE_ACCESS_TOKEN_FILE", "/var/run/secrets/olares-device-access/token"),
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, cfg); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

func run(ctx context.Context, cfg config) error {
	pulseDir := filepath.Join(cfg.RuntimeDir, "pulse")
	streamDir := filepath.Join(cfg.RuntimeDir, "streams")
	if err := os.MkdirAll(pulseDir, 0o777); err != nil {
		return err
	}
	if err := os.MkdirAll(streamDir, 0o700); err != nil {
		return err
	}
	pulseSocket := filepath.Join(pulseDir, "native")
	_ = os.Remove(pulseSocket)
	command := exec.CommandContext(ctx, "pulseaudio", "--daemonize=no", "--system=false", "--exit-idle-time=-1", "--use-pid-file=false", "-n",
		"--load=module-native-protocol-unix socket="+pulseSocket+" auth-anonymous=1")
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		return fmt.Errorf("start PulseAudio proxy: %w", err)
	}
	pulseExit := make(chan error, 1)
	go func() { pulseExit <- command.Wait() }()
	if err := waitForSocket(ctx, pulseSocket, 5*time.Second); err != nil {
		return err
	}
	p := &proxy{
		config: cfg, server: "unix:" + pulseSocket, events: newPulseEvents(),
		modules: make(map[string]activeModule), desired: make(map[string]audiobroker.BluetoothAudioCapabilityAuthorization),
	}
	go p.events.run(ctx, p.server)
	go p.watchAgent(ctx)
	go p.retryModules(ctx)
	defer p.stopAll()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-pulseExit:
		return fmt.Errorf("PulseAudio proxy exited: %w", err)
	}
}

// applyDesired holds p.mu only to update the maps. pactl runs outside the lock
// so a stalled PulseAudio cannot block the stream goroutines or revocation.
// Revocation happens first and always completes; a capability that fails to
// load is reported but does not affect the others.
func (p *proxy) applyDesired(ctx context.Context, desired map[string]audiobroker.BluetoothAudioCapabilityAuthorization) error {
	p.mu.Lock()
	p.desired = desired
	var removed []activeModule
	for key, module := range p.modules {
		if _, exists := desired[key]; exists {
			continue
		}
		module.cancel()
		removed = append(removed, module)
		delete(p.modules, key)
	}
	p.mu.Unlock()

	for _, module := range removed {
		p.unloadModule(module)
	}
	return p.loadMissing(ctx)
}

// loadMissing loads every desired capability that has no module yet. It never
// changes p.desired, so a retry cannot resurrect a revoked capability.
func (p *proxy) loadMissing(ctx context.Context) error {
	p.loadMu.Lock()
	defer p.loadMu.Unlock()
	p.mu.Lock()
	var missing []audiobroker.BluetoothAudioCapabilityAuthorization
	for key, capability := range p.desired {
		if _, exists := p.modules[key]; !exists {
			missing = append(missing, capability)
		}
	}
	p.mu.Unlock()

	var failures []error
	for _, capability := range missing {
		module, err := p.startModule(ctx, capability)
		if err != nil {
			log.Printf("load Bluetooth audio %s/%s: %v", capability.Ref, capability.Direction, err)
			failures = append(failures, fmt.Errorf("%s/%s: %w", capability.Ref, capability.Direction, err))
			continue
		}
		key := moduleKey(capability)
		p.mu.Lock()
		_, stillDesired := p.desired[key]
		_, loaded := p.modules[key]
		if stillDesired && !loaded {
			p.modules[key] = module
		}
		p.mu.Unlock()
		if !stillDesired || loaded {
			module.cancel()
			p.unloadModule(module)
		}
	}
	return errors.Join(failures...)
}

// retryModules reloads capabilities whose module failed to load. The agent
// only sends a snapshot when authorizations change, so without this a single
// failure would last until the next change.
func (p *proxy) retryModules(ctx context.Context) {
	delay := moduleRetryMinDelay
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if err := p.loadMissing(ctx); err != nil {
			delay = min(2*delay, moduleRetryMaxDelay)
			continue
		}
		delay = moduleRetryMinDelay
	}
}

// unloadStaleModules unloads modules that still own the sink or source name of
// a capability being loaded. Such a module is left behind when an earlier
// unload failed, and PulseAudio rejects a second module with the same name.
// The caller holds loadMu and the capability has no tracked module, so any
// match is stale.
func (p *proxy) unloadStaleModules(ctx context.Context, nameArgument string) {
	output, err := p.pactl(ctx, "list", "short", "modules")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || !slices.Contains(fields[2:], nameArgument) {
			continue
		}
		log.Printf("unloading stale PulseAudio module %s (%s)", fields[0], nameArgument)
		if _, err := p.pactl(ctx, "unload-module", fields[0]); err != nil {
			log.Printf("unload stale PulseAudio module %s: %v", fields[0], err)
		}
	}
}

func (p *proxy) unloadModule(module activeModule) {
	if _, err := p.pactl(context.Background(), "unload-module", module.index); err != nil {
		log.Printf("unload PulseAudio module %s: %v", module.index, err)
	}
	_ = os.Remove(module.fifo)
}

func (p *proxy) pactl(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, pactlTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "pactl", append([]string{"-s", p.server}, args...)...)
	command.WaitDelay = time.Second
	var stdout, stderr strings.Builder
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("pactl %s timed out after %s", args[0], pactlTimeout)
		}
		return nil, fmt.Errorf("pactl %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return []byte(stdout.String()), nil
}

func (p *proxy) watchAgent(ctx context.Context) {
	for ctx.Err() == nil {
		token, err := readToken(p.config.AgentTokenFile)
		if err == nil {
			err = deviceaccess.WatchAuthorizations(ctx, p.config.AgentSocket, token, func(snapshot deviceaccess.Response) error {
				return p.acceptAgentSnapshot(ctx, snapshot)
			})
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("device access agent watch interrupted: %v", err)
			p.revokeAll()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// acceptAgentSnapshot never fails the watch for a local load error: ending the
// watch revokes every capability, including streams that are already running.
// Failed capabilities are retried by retryModules.
func (p *proxy) acceptAgentSnapshot(ctx context.Context, snapshot deviceaccess.Response) error {
	if err := p.applyDesired(ctx, agentCapabilities(snapshot)); err != nil && ctx.Err() == nil {
		log.Printf("some Bluetooth audio capabilities are not loaded yet: %v", err)
	}
	return nil
}

func agentCapabilities(snapshot deviceaccess.Response) map[string]audiobroker.BluetoothAudioCapabilityAuthorization {
	capabilities := make(map[string]audiobroker.BluetoothAudioCapabilityAuthorization, len(snapshot.Capabilities))
	for _, capability := range snapshot.Capabilities {
		converted := audiobroker.BluetoothAudioCapabilityAuthorization{
			SessionRef: capability.SessionRef, HolderEpoch: capability.HolderEpoch,
			Ref: capability.Ref, AdapterRef: capability.AdapterRef, Adapter: capability.Adapter,
			Address: capability.Address, Direction: capability.Direction, Backend: capability.Backend,
			SessionManager: capability.SessionManager, Profiles: append([]string(nil), capability.Profiles...), Ticket: capability.Ticket,
		}
		if converted.Direction != "capture" && converted.Direction != "playback" {
			continue
		}
		if converted.Ticket == "" {
			log.Printf("ignoring agent capability %s/%s without a signed ticket", converted.Ref, converted.Direction)
			continue
		}
		capabilities[moduleKey(converted)] = converted
	}
	return capabilities
}

func (p *proxy) startModule(parent context.Context, capability audiobroker.BluetoothAudioCapabilityAuthorization) (activeModule, error) {
	key := moduleKey(capability)
	fifo := filepath.Join(p.config.RuntimeDir, "streams", key+".fifo")
	// PulseAudio closes fd 0 when a pipe module fails to create its FIFO,
	// breaking whichever client later receives that descriptor. Never ask it
	// to load a module whose FIFO path is still occupied.
	if err := os.Remove(fifo); err != nil && !errors.Is(err, os.ErrNotExist) {
		return activeModule{}, fmt.Errorf("clear FIFO path %s: %w", fifo, err)
	}
	name := "olares_bt_" + capability.Direction + "." + key
	moduleName := "module-pipe-source"
	arguments := []string{"source_name=" + name, "file=" + fifo, "format=s16le", "rate=48000", "channels=1"}
	if capability.Direction == "playback" {
		moduleName = "module-pipe-sink"
		arguments = []string{"sink_name=" + name, "file=" + fifo, "format=s16le", "rate=48000", "channels=2"}
	}
	p.unloadStaleModules(parent, arguments[0])
	output, err := p.pactl(parent, append([]string{"load-module", moduleName}, arguments...)...)
	if err != nil {
		_ = os.Remove(fifo)
		return activeModule{}, fmt.Errorf("load %s: %w", moduleName, err)
	}
	index := strings.TrimSpace(string(output))
	streamCtx, cancel := context.WithCancel(parent)
	go p.forward(streamCtx, key, fifo, name)
	return activeModule{index: index, cancel: cancel, fifo: fifo}, nil
}

func (p *proxy) forward(ctx context.Context, key, fifo, objectName string) {
	for ctx.Err() == nil {
		capability, exists := p.desiredCapability(key)
		if !exists {
			return
		}
		if capability.Direction == "capture" {
			if _, err := drainFIFO(fifo); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("drain capture FIFO %s: %v", capability.Ref, err)
			}
			if err := p.waitForPulseObjectRunning(ctx, "sources", objectName); err != nil {
				return
			}
		}
		established, err := p.forwardOnce(ctx, capability, fifo, objectName)
		if err != nil && ctx.Err() == nil && !errors.Is(err, errPulseSourceStopped) {
			log.Printf("audio stream %s/%s interrupted: %v", capability.Ref, capability.Direction, err)
		}
		if errors.Is(err, errPulseSourceStopped) {
			continue
		}
		delay := streamRetryDelay
		if established {
			delay = streamRestartDelay
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// forwardOnce reports whether the broker accepted the stream, so a stream that
// was flowing is restarted promptly while a refused one backs off.
func (p *proxy) forwardOnce(ctx context.Context, capability audiobroker.BluetoothAudioCapabilityAuthorization, fifo, objectName string) (bool, error) {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", p.config.BrokerSocket)
	if err != nil {
		return false, err
	}
	// The FIFO is opened O_RDWR, so the proxy holds both ends: a blocked read
	// never sees EOF and a blocked write never sees EPIPE. Closing the
	// connection alone cannot unblock the copy; abort must close the pipe too.
	streamCtx, abort := context.WithCancel(ctx)
	var pipeMu sync.Mutex
	var pipe *os.File
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		<-streamCtx.Done()
		_ = connection.Close()
		pipeMu.Lock()
		if pipe != nil {
			_ = pipe.Close()
		}
		pipeMu.Unlock()
	}()
	defer func() {
		abort()
		<-closed
	}()
	operation := audiobroker.OperationCapture
	if capability.Direction == "playback" {
		operation = audiobroker.OperationPlayback
	}
	request := audiobroker.BrokerRequest{
		Ticket: capability.Ticket, Operation: operation,
		Ref: capability.Ref, Direction: capability.Direction,
	}
	if err := audiobroker.WriteControlMessage(connection, request); err != nil {
		return false, err
	}
	decoder := json.NewDecoder(connection)
	var response audiobroker.BrokerResponse
	if err := decoder.Decode(&response); err != nil {
		return false, err
	}
	if !response.OK {
		return false, errors.New(response.Error)
	}
	opened, err := openFIFO(fifo)
	if err != nil {
		return true, err
	}
	pipeMu.Lock()
	pipe = opened
	aborted := streamCtx.Err() != nil
	pipeMu.Unlock()
	if aborted {
		_ = opened.Close()
		return true, ctx.Err()
	}
	if operation == audiobroker.OperationCapture {
		stopped := make(chan struct{}, 1)
		go p.abortWhenPulseObjectStops(streamCtx, abort, "sources", objectName, stopped)
		_, err = copyAudioFrames(opened, io.MultiReader(decoder.Buffered(), connection), 2)
		select {
		case <-stopped:
			return true, errPulseSourceStopped
		default:
		}
		return true, err
	}
	_, err = copyAudioFrames(connection, opened, 4)
	return true, err
}

// openFIFO hands Go a non-blocking descriptor so the file joins the runtime
// poller and Close interrupts a blocked Read or Write. os.OpenFile keeps FIFOs
// out of the poller on Darwin, where such a Close would not return.
func openFIFO(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func (p *proxy) waitForPulseObjectRunning(ctx context.Context, kind, name string) error {
	for {
		changed := p.events.next()
		running, err := p.pulseObjectRunning(ctx, kind, name)
		if err == nil && running {
			return nil
		}
		if err := waitPulseChange(ctx, changed); err != nil {
			return err
		}
	}
}

func (p *proxy) abortWhenPulseObjectStops(ctx context.Context, abort context.CancelFunc, kind, name string, stopped chan<- struct{}) {
	for {
		changed := p.events.next()
		running, err := p.pulseObjectRunning(ctx, kind, name)
		if ctx.Err() != nil {
			return
		}
		if err == nil && !running {
			select {
			case stopped <- struct{}{}:
			default:
			}
			abort()
			return
		}
		if waitPulseChange(ctx, changed) != nil {
			return
		}
	}
}

func waitPulseChange(ctx context.Context, changed <-chan struct{}) error {
	timer := time.NewTimer(pulseStateResyncInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-changed:
	case <-timer.C:
	}
	return nil
}

func (p *proxy) pulseObjectRunning(ctx context.Context, kind, name string) (bool, error) {
	output, err := p.pactl(ctx, "list", "short", kind)
	if err != nil {
		return false, err
	}
	return pulseObjectIsRunning(output, name), nil
}

func pulseObjectIsRunning(output []byte, name string) bool {
	for _, line := range strings.Split(string(output), "\n") {
		columns := strings.Split(line, "\t")
		if len(columns) >= 2 && columns[1] == name {
			return strings.EqualFold(strings.TrimSpace(columns[len(columns)-1]), "RUNNING")
		}
	}
	return false
}

func drainFIFO(path string) (int64, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer syscall.Close(fd)
	buffer := make([]byte, 32*1024)
	var drained int64
	for {
		n, readErr := syscall.Read(fd, buffer)
		drained += int64(n)
		if readErr == nil {
			if n == 0 {
				return drained, nil
			}
			continue
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, syscall.EAGAIN) || errors.Is(readErr, syscall.EWOULDBLOCK) {
			return drained, nil
		}
		return drained, readErr
	}
}

// copyAudioFrames preserves PCM frame boundaries across stream reads. Unix
// sockets and io.MultiReader may return partial frames even when the producer
// writes aligned audio. PulseAudio's pipe modules require each FIFO write to
// contain whole frames.
func copyAudioFrames(dst io.Writer, src io.Reader, frameSize int) (int64, error) {
	if frameSize <= 0 {
		return 0, fmt.Errorf("invalid audio frame size %d", frameSize)
	}
	buffer := make([]byte, 32*1024+frameSize-1)
	pending := 0
	var written int64
	for {
		n, readErr := src.Read(buffer[pending:])
		total := pending + n
		aligned := total - total%frameSize
		if aligned > 0 {
			nw, writeErr := writeFull(dst, buffer[:aligned])
			written += int64(nw)
			if writeErr != nil {
				return written, writeErr
			}
		}
		pending = copy(buffer, buffer[aligned:total])
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if pending != 0 {
					return written, io.ErrUnexpectedEOF
				}
				return written, nil
			}
			return written, readErr
		}
		if n == 0 {
			return written, io.ErrNoProgress
		}
	}
}

func writeFull(dst io.Writer, data []byte) (int, error) {
	written := 0
	for len(data) > 0 {
		n, err := dst.Write(data)
		written += n
		data = data[n:]
		if err != nil {
			return written, err
		}
		if n == 0 {
			return written, io.ErrShortWrite
		}
	}
	return written, nil
}

func (p *proxy) stopAll() {
	p.revokeAll()
}

func (p *proxy) revokeAll() {
	p.mu.Lock()
	removed := make([]activeModule, 0, len(p.modules))
	for key, module := range p.modules {
		module.cancel()
		removed = append(removed, module)
		delete(p.modules, key)
	}
	p.desired = make(map[string]audiobroker.BluetoothAudioCapabilityAuthorization)
	p.mu.Unlock()
	for _, module := range removed {
		p.unloadModule(module)
	}
}

func (p *proxy) desiredCapability(key string) (audiobroker.BluetoothAudioCapabilityAuthorization, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	capability, exists := p.desired[key]
	return capability, exists
}

func moduleKey(capability audiobroker.BluetoothAudioCapabilityAuthorization) string {
	digest := sha256.Sum256([]byte(capability.Ref + "\x00" + capability.Direction))
	return hex.EncodeToString(digest[:8])
}

func readToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("device access token is empty")
	}
	return token, nil
}

func waitForSocket(ctx context.Context, path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("timed out waiting for %s", path)
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
