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
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
)

type config struct {
	BrokerSocket string
	TokenFile    string
	RuntimeDir   string
	PollInterval time.Duration
}

type activeModule struct {
	index  string
	cancel context.CancelFunc
	fifo   string
}

type proxy struct {
	config  config
	server  string
	mu      sync.Mutex
	modules map[string]activeModule
}

func main() {
	interval, err := time.ParseDuration(envOrDefault("AUDIO_PROXY_POLL_INTERVAL", "3s"))
	if err != nil || interval <= 0 {
		log.Fatalf("invalid AUDIO_PROXY_POLL_INTERVAL")
	}
	cfg := config{
		BrokerSocket: envOrDefault("AUDIO_BROKER_SOCKET", "/run/olares-audio-broker/control.sock"),
		TokenFile:    envOrDefault("AUDIO_PROXY_TOKEN_FILE", "/var/run/secrets/olares-bluetooth/token"),
		RuntimeDir:   envOrDefault("AUDIO_PROXY_RUNTIME_DIR", "/run/olares-audio"),
		PollInterval: interval,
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
	if err := waitForSocket(ctx, pulseSocket, 20*time.Second); err != nil {
		return err
	}
	p := &proxy{config: cfg, server: "unix:" + pulseSocket, modules: make(map[string]activeModule)}
	defer p.stopAll()
	ticker := time.NewTicker(cfg.PollInterval)
	defer ticker.Stop()
	for {
		if err := p.reconcile(ctx); err != nil {
			log.Printf("audio authorization reconcile failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-pulseExit:
			return fmt.Errorf("PulseAudio proxy exited: %w", err)
		case <-ticker.C:
		}
	}
}

func (p *proxy) reconcile(ctx context.Context) error {
	token, err := readToken(p.config.TokenFile)
	if err != nil {
		return err
	}
	authorization, err := listAuthorizations(ctx, p.config.BrokerSocket, token)
	if err != nil {
		p.revokeAll()
		return err
	}
	desired := make(map[string]audiobroker.BluetoothAudioCapabilityAuthorization)
	for _, capability := range authorization.Capabilities {
		if capability.Direction == "capture" || capability.Direction == "playback" {
			desired[moduleKey(capability)] = capability
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, module := range p.modules {
		if _, exists := desired[key]; exists {
			continue
		}
		module.cancel()
		_ = exec.Command("pactl", "-s", p.server, "unload-module", module.index).Run()
		_ = os.Remove(module.fifo)
		delete(p.modules, key)
	}
	for key, capability := range desired {
		if _, exists := p.modules[key]; exists {
			continue
		}
		module, err := p.startModule(ctx, capability)
		if err != nil {
			return err
		}
		p.modules[key] = module
	}
	return nil
}

func (p *proxy) startModule(parent context.Context, capability audiobroker.BluetoothAudioCapabilityAuthorization) (activeModule, error) {
	key := moduleKey(capability)
	fifo := filepath.Join(p.config.RuntimeDir, "streams", key+".fifo")
	_ = os.Remove(fifo)
	name := "olares_bt_" + capability.Direction + "." + key
	moduleName := "module-pipe-source"
	arguments := []string{"source_name=" + name, "file=" + fifo, "format=s16le", "rate=48000", "channels=1"}
	if capability.Direction == "playback" {
		moduleName = "module-pipe-sink"
		arguments = []string{"sink_name=" + name, "file=" + fifo, "format=s16le", "rate=48000", "channels=2"}
	}
	commandArgs := append([]string{"-s", p.server, "load-module", moduleName}, arguments...)
	output, err := exec.Command("pactl", commandArgs...).CombinedOutput()
	if err != nil {
		_ = os.Remove(fifo)
		return activeModule{}, fmt.Errorf("load %s: %w: %s", moduleName, err, strings.TrimSpace(string(output)))
	}
	index := strings.TrimSpace(string(output))
	streamCtx, cancel := context.WithCancel(parent)
	go p.forward(streamCtx, capability, fifo)
	return activeModule{index: index, cancel: cancel, fifo: fifo}, nil
}

func (p *proxy) forward(ctx context.Context, capability audiobroker.BluetoothAudioCapabilityAuthorization, fifo string) {
	for ctx.Err() == nil {
		if err := p.forwardOnce(ctx, capability, fifo); err != nil && ctx.Err() == nil {
			log.Printf("audio stream %s/%s interrupted: %v", capability.Ref, capability.Direction, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (p *proxy) forwardOnce(ctx context.Context, capability audiobroker.BluetoothAudioCapabilityAuthorization, fifo string) error {
	token, err := readToken(p.config.TokenFile)
	if err != nil {
		return err
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", p.config.BrokerSocket)
	if err != nil {
		return err
	}
	defer connection.Close()
	streamDone := make(chan struct{})
	defer close(streamDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = connection.Close()
		case <-streamDone:
		}
	}()
	operation := audiobroker.OperationCapture
	if capability.Direction == "playback" {
		operation = audiobroker.OperationPlayback
	}
	if err := json.NewEncoder(connection).Encode(audiobroker.BrokerRequest{Token: token, Operation: operation, Ref: capability.Ref, Direction: capability.Direction}); err != nil {
		return err
	}
	decoder := json.NewDecoder(connection)
	var response audiobroker.BrokerResponse
	if err := decoder.Decode(&response); err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	pipe, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer pipe.Close()
	if operation == audiobroker.OperationCapture {
		_, err = copyAudioFrames(pipe, io.MultiReader(decoder.Buffered(), connection), 2)
		return err
	}
	_, err = copyAudioFrames(connection, pipe, 4)
	return err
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

func listAuthorizations(ctx context.Context, socket, token string) (audiobroker.BluetoothAudioAuthorizationsResponse, error) {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return audiobroker.BluetoothAudioAuthorizationsResponse{}, err
	}
	defer connection.Close()
	if err := json.NewEncoder(connection).Encode(audiobroker.BrokerRequest{Token: token, Operation: audiobroker.OperationList}); err != nil {
		return audiobroker.BluetoothAudioAuthorizationsResponse{}, err
	}
	var response audiobroker.BrokerResponse
	if err := json.NewDecoder(connection).Decode(&response); err != nil {
		return audiobroker.BluetoothAudioAuthorizationsResponse{}, err
	}
	if !response.OK || response.Authorization == nil {
		return audiobroker.BluetoothAudioAuthorizationsResponse{}, errors.New(response.Error)
	}
	return *response.Authorization, nil
}

func (p *proxy) stopAll() {
	p.revokeAll()
}

func (p *proxy) revokeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, module := range p.modules {
		module.cancel()
		_ = exec.Command("pactl", "-s", p.server, "unload-module", module.index).Run()
		_ = os.Remove(module.fifo)
		delete(p.modules, key)
	}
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
		return "", errors.New("audio proxy token is empty")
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
