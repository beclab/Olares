package hostruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"
)

const probeLimit = 5 * time.Second

type backend struct {
	root   string
	remote string
	stderr io.Writer
}

func (backend backend) graph(ctx context.Context, remote string) (graph, error) {
	ctx, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pw-dump", "--remote", remote).Output()
	if err != nil {
		return nil, fmt.Errorf("read PipeWire graph: %w", err)
	}
	return decodeGraph(out)
}

type listener struct {
	cancel context.CancelFunc
	exited chan struct{}
	stage  string
	grant  string
	proxy  *socketProxy
}

func (listener *listener) alive() bool {
	select {
	case <-listener.exited:
		return false
	default:
		return true
	}
}

func (listener *listener) close() {
	if listener.proxy != nil {
		listener.proxy.close()
	}
	listener.cancel()
	<-listener.exited
	_ = os.RemoveAll(listener.stage)
}

func (backend backend) open(ctx context.Context, scope scope, publish bool) (_ *listener, err error) {
	stage, err := os.MkdirTemp(backend.root, ".scope-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(stage, bluetoothaudio.Remote)
	appID := scope.metadata()
	if appID == "" {
		appID = "-"
	}
	lifetime, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(lifetime, "bluetooth-audio-security-context",
		backend.remote, socket, "g-"+scope.id, appID)
	cmd.Stderr = backend.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		_ = os.RemoveAll(stage)
		return nil, err
	}
	entry := &listener{cancel: cancel, exited: make(chan struct{}), stage: stage, grant: appID}
	go func() {
		_ = cmd.Wait()
		close(entry.exited)
	}()
	defer func() {
		if err != nil {
			entry.close()
		}
	}()

	if err = backend.check(ctx, socket, scope, entry.exited); err != nil {
		return nil, err
	}
	if publish {
		entry.proxy, err = listenProxy(filepath.Join(backend.root, scope.id), bluetoothaudio.Remote, socket)
		if err != nil {
			return nil, err
		}
	}
	return entry, nil
}

func (backend backend) check(ctx context.Context, socket string, scope scope, exited <-chan struct{}) error {
	probe, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	timer := time.NewTicker(50 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-exited:
			return fmt.Errorf("native PipeWire SecurityContext exited before isolation verification")
		case <-probe.Done():
			return fmt.Errorf("native PipeWire SecurityContext was not ready: %w", probe.Err())
		case <-timer.C:
		}
		if info, err := os.Lstat(socket); err != nil || info.Mode()&os.ModeSocket == 0 {
			continue
		}
		limited, err := backend.graph(probe, socket)
		if err != nil {
			return fmt.Errorf("verify restricted PipeWire probe: %w", err)
		}
		system, err := backend.graph(probe, backend.remote)
		if err != nil {
			return err
		}
		return scope.verify(limited, system)
	}
}

func (scope scope) permittedNode(objects graph, node graphObject) bool {
	path := objects.devicePath(node)
	if path == "" || node.property("api.bluez5.internal") == "true" {
		return false
	}
	var direction string
	switch node.property("media.class") {
	case "Audio/Source":
		direction = "r"
	case "Audio/Sink":
		direction = "w"
	default:
		return false
	}
	_, permitted := scope.allowed[direction+path]
	return permitted
}

func (scope scope) permittedPort(objects graph, port graphObject) bool {
	id, ok := port.parent("node.id")
	if !ok {
		return false
	}
	node := objects[id]
	if !scope.permittedNode(objects, node) {
		return false
	}
	if node.property("media.class") == "Audio/Source" {
		return port.property("port.direction") == "out"
	}
	return port.property("port.direction") == "in"
}

func (scope scope) verify(limited, system graph) error {
	foundPolicy := false
	for id, object := range limited {
		switch object.Type {
		case coreType:
			if id == 0 {
				continue
			}
		case clientType:
			if object.property("pipewire.sec.engine") == accessEngine &&
				object.property("pipewire.sec.instance-id") == "g-"+scope.id &&
				object.property("pipewire.access") == "restricted" &&
				object.property("pipewire.access.effective") == accessEngine {
				foundPolicy = true
				continue
			}
		case factoryType:
			if object.property("factory.name") == "client-node" {
				continue
			}
		case deviceType:
			physical := system[id]
			path := physical.property("api.bluez5.path")
			_, capture := scope.allowed["r"+path]
			_, playback := scope.allowed["w"+path]
			if physical.property("object.serial") != "" &&
				physical.property("object.serial") == object.property("object.serial") &&
				physical.property("device.api") == "bluez5" && (capture || playback) {
				continue
			}
		case nodeType:
			physical := system[id]
			if physical.property("object.serial") != "" &&
				physical.property("object.serial") == object.property("object.serial") &&
				scope.permittedNode(system, physical) {
				continue
			}
		case portType:
			physical := system[id]
			if physical.property("object.serial") != "" &&
				physical.property("object.serial") == object.property("object.serial") &&
				scope.permittedPort(system, physical) {
				continue
			}
		}
		return fmt.Errorf("refusing to expose unexpected PipeWire object %s (%d)", object.Type, id)
	}
	if !foundPolicy {
		return fmt.Errorf("WirePlumber Olares permission hook was not applied to the native client")
	}
	return nil
}

const deviceStateFile = "device-state.json"

func (backend backend) publishDeviceState(scope scope, system graph) error {
	directory := filepath.Join(backend.root, scope.id)
	if err := secureDirectory(directory, 0755); err != nil {
		return err
	}
	state, err := json.Marshal(scope.deviceState(system))
	if err != nil {
		return err
	}
	path := filepath.Join(directory, deviceStateFile)
	if previous, err := os.ReadFile(path); err == nil && bytes.Equal(previous, state) {
		return nil
	}
	file, err := os.CreateTemp(directory, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(state); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Chmod(0644); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func lockRoot(directory string) (*os.File, error) {
	if err := secureDirectory(directory, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(directory, ".provider.lock")
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("Bluetooth audio provider lock: %w", err)
	}
	return lock, nil
}

func probeScope() scope {
	return scope{id: strings.Repeat("0", 64)}
}
