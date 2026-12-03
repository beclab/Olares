package inputbroker

import (
	"crypto/sha1"
	"fmt"
	"path/filepath"
	"sync"
)

const (
	ResourceName      = "devices.bytetrade.io/gamepad-proxy"
	DefaultRuntimeDir = "/run/olares-input-broker"
)

type Slot struct {
	Index         int
	EventPath     string
	HostPath      string
	ContainerPath string
	DeviceID      string

	mu    sync.Mutex
	write func([]byte) error
	close func() error
}

func (s *Slot) Write(event []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.write == nil {
		return fmt.Errorf("input slot %d is closed", s.Index)
	}
	return s.write(event)
}

func (s *Slot) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.close == nil {
		return nil
	}
	err := s.close()
	s.close = nil
	s.write = nil
	return err
}

type Pool struct {
	Slots []*Slot
}

func NewPool(count int, runtimeDir string) (*Pool, error) {
	if runtimeDir == "" {
		runtimeDir = DefaultRuntimeDir
	}
	if count <= 0 {
		return nil, fmt.Errorf("input slot count must be positive")
	}
	return newPool(count, filepath.Join(runtimeDir, "devices"))
}

func (p *Pool) Close() error {
	if p == nil {
		return nil
	}
	var first error
	for _, slot := range p.Slots {
		if err := slot.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func deviceID(path string) string {
	h := sha1.New()
	h.Write([]byte("0"))
	h.Write([]byte(path))
	return fmt.Sprintf("%x", h.Sum(nil))
}
