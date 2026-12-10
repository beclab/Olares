package audiobroker

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/bindings"
	deviceaccessticket "github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/ticket"
)

type Streamer interface {
	Capture(context.Context, string, io.Writer) error
	Playback(context.Context, string, io.Reader) error
}

type Server struct {
	SocketPath        string
	Endpoints         func() []Endpoint
	ResolveTarget     func(context.Context, BluetoothAudioCapabilityAuthorization, string) (string, error)
	Streamer          Streamer
	MaxConnections    int
	MaxStreams        int
	PublicKey         ed25519.PublicKey
	PublicKeyProvider func() (ed25519.PublicKey, error)
	Bindings          *BindingView
	ClockSkew         time.Duration

	streamMu      sync.Mutex
	activeStreams map[string]struct{}
}

const (
	bindingActivationTimeout = 3 * time.Second
	commandWaitDelay         = time.Second
	DefaultMaxConnections    = 64
	DefaultMaxStreams        = 16
)

func (s *Server) Serve(ctx context.Context) error {
	if s.SocketPath == "" || s.Endpoints == nil || s.Streamer == nil || s.Bindings == nil ||
		(len(s.PublicKey) != ed25519.PublicKeySize && s.PublicKeyProvider == nil) {
		return errors.New("audio broker server is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(s.SocketPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(s.SocketPath)
	listener, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		return err
	}
	defer listener.Close()
	defer os.Remove(s.SocketPath)
	if err := os.Chmod(s.SocketPath, 0o666); err != nil {
		return err
	}
	maxConnections := s.MaxConnections
	if maxConnections <= 0 {
		maxConnections = DefaultMaxConnections
	}
	connectionSlots := make(chan struct{}, maxConnections)
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	for {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return acceptErr
		}
		select {
		case connectionSlots <- struct{}{}:
			go func() {
				defer func() { <-connectionSlots }()
				s.handleSafely(ctx, connection)
			}()
		default:
			_ = connection.SetWriteDeadline(time.Now().Add(time.Second))
			_ = writeBrokerResponse(connection, BrokerResponse{Error: "audio broker connection limit reached"})
			_ = connection.Close()
		}
	}
}

func (s *Server) handleSafely(ctx context.Context, connection net.Conn) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logAudioBrokerPanic("connection", recovered)
			_ = connection.Close()
		}
	}()
	s.handle(ctx, connection)
}

func logAudioBrokerPanic(component string, recovered any) {
	fmt.Fprintf(os.Stderr, "audio broker %s panic: %v\n%s", component, recovered, debug.Stack())
}

func (s *Server) handle(ctx context.Context, connection net.Conn) {
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(30 * time.Second))
	decoder := json.NewDecoder(io.LimitReader(connection, 1<<20))
	var request BrokerRequest
	if err := decoder.Decode(&request); err != nil {
		writeBrokerResponse(connection, BrokerResponse{Error: "decode request: " + err.Error()})
		return
	}
	if request.Operation != OperationCapture && request.Operation != OperationPlayback {
		writeBrokerResponse(connection, BrokerResponse{Error: "unsupported operation"})
		return
	}
	direction := "capture"
	if request.Operation == OperationPlayback {
		direction = "playback"
	}
	capability, binding, node, err := s.authorizeStream(request, direction)
	if err != nil {
		writeBrokerResponse(connection, BrokerResponse{Error: "authorize stream: " + err.Error()})
		return
	}
	if !s.Bindings.WaitActive(ctx, binding, bindingActivationTimeout) {
		writeBrokerResponse(connection, BrokerResponse{Error: "authorize stream: capability is not active on the device access agent"})
		return
	}
	if agentNode := s.Bindings.Node(); node != agentNode {
		writeBrokerResponse(connection, BrokerResponse{Error: fmt.Sprintf("authorize stream: ticket is for node %q, local agent reports %q", node, agentNode)})
		return
	}
	target := EndpointTarget(s.Endpoints(), capability, direction)
	if target == "" && s.ResolveTarget != nil {
		target, err = s.ResolveTarget(ctx, capability, direction)
		if err != nil {
			writeBrokerResponse(connection, BrokerResponse{Error: "activate authorized endpoint: " + err.Error()})
			return
		}
	}
	if target == "" {
		writeBrokerResponse(connection, BrokerResponse{Error: "authorized endpoint is not active"})
		return
	}
	releaseStream, err := s.acquireStream(binding)
	if err != nil {
		writeBrokerResponse(connection, BrokerResponse{Error: err.Error()})
		return
	}
	defer releaseStream()
	if err := writeBrokerResponse(connection, BrokerResponse{OK: true}); err != nil {
		return
	}
	_ = connection.SetDeadline(time.Time{})
	// The ticket only authorizes opening the stream. Revocation of an open
	// stream comes from the agent's binding snapshots.
	streamContext, cancel := context.WithCancel(ctx)
	defer cancel()
	// CommandContext terminates parec/pacat, but os/exec also waits for the
	// goroutines copying their pipes. Close the external socket on every stream
	// cancellation so those goroutines cannot remain blocked on client I/O.
	go func() {
		<-streamContext.Done()
		_ = connection.Close()
	}()
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				logAudioBrokerPanic("binding revocation", recovered)
				cancel()
			}
		}()
		s.Bindings.RevokeWhenInactive(streamContext, binding, cancel)
	}()
	if request.Operation == OperationCapture {
		_ = s.Streamer.Capture(streamContext, target, connection)
		return
	}
	_ = s.Streamer.Playback(streamContext, target, io.MultiReader(decoder.Buffered(), connection))
}

func (s *Server) acquireStream(binding string) (func(), error) {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	if s.activeStreams == nil {
		s.activeStreams = make(map[string]struct{})
	}
	if _, exists := s.activeStreams[binding]; exists {
		return nil, errors.New("audio stream is already active for this binding")
	}
	maxStreams := s.MaxStreams
	if maxStreams <= 0 {
		maxStreams = DefaultMaxStreams
	}
	if len(s.activeStreams) >= maxStreams {
		return nil, errors.New("audio broker stream limit reached")
	}
	s.activeStreams[binding] = struct{}{}
	return func() {
		s.streamMu.Lock()
		delete(s.activeStreams, binding)
		s.streamMu.Unlock()
	}, nil
}

// authorizeStream verifies the ticket and returns the capability it grants,
// the agent binding that keeps the stream alive, and the node it was issued
// for. The node is checked against the agent's snapshot by the caller.
func (s *Server) authorizeStream(request BrokerRequest, direction string) (BluetoothAudioCapabilityAuthorization, string, string, error) {
	if request.Ticket == "" {
		return BluetoothAudioCapabilityAuthorization{}, "", "", errors.New("ticket is required")
	}
	publicKey, err := s.verificationKey()
	if err != nil {
		return BluetoothAudioCapabilityAuthorization{}, "", "", err
	}
	claims, err := deviceaccessticket.VerifyTicket(publicKey, request.Ticket, deviceaccessticket.VerifyOptions{
		Now:       time.Now(),
		ClockSkew: s.ClockSkew,
		Ref:       request.Ref,
		Direction: direction,
	})
	if err != nil {
		return BluetoothAudioCapabilityAuthorization{}, "", "", err
	}
	capability := BluetoothAudioCapabilityAuthorization{
		SessionRef: claims.SessionRef, HolderEpoch: claims.HolderEpoch,
		Ref:        claims.Ref,
		AdapterRef: claims.AdapterRef,
		Adapter:    claims.Adapter,
		Address:    claims.Address,
		Direction:  claims.Direction,
		Ticket:     request.Ticket,
	}
	binding := bindings.Key(claims.Namespace, claims.PodUID, claims.SessionRef, claims.HolderEpoch, claims.Ref, claims.Direction)
	return capability, binding, claims.Node, nil
}

func (s *Server) verificationKey() (ed25519.PublicKey, error) {
	if s.PublicKeyProvider != nil {
		publicKey, err := s.PublicKeyProvider()
		if err != nil {
			return nil, fmt.Errorf("load ticket verification key: %w", err)
		}
		if len(publicKey) != ed25519.PublicKeySize {
			return nil, errors.New("ticket verification key has invalid size")
		}
		return publicKey, nil
	}
	if len(s.PublicKey) != ed25519.PublicKeySize {
		return nil, errors.New("ticket verification is unavailable")
	}
	return s.PublicKey, nil
}

func writeBrokerResponse(writer io.Writer, response BrokerResponse) error {
	return WriteControlMessage(writer, response)
}

// EndpointTarget returns the active backend object authorized for one stream.
// Directions is checked independently of the target lists because sound
// servers can briefly retain stale source or sink objects during a profile
// transition.
func EndpointTarget(endpoints []Endpoint, capability BluetoothAudioCapabilityAuthorization, direction string) string {
	for _, endpoint := range endpoints {
		if endpoint.Adapter != capability.Adapter || normalizeAddress(endpoint.Address) != normalizeAddress(capability.Address) || !endpoint.Online || !endpoint.Selectable {
			continue
		}
		if !slices.Contains(endpoint.Directions, direction) {
			continue
		}
		if direction == "capture" && len(endpoint.CaptureTargets) > 0 {
			return endpoint.CaptureTargets[0]
		}
		if direction == "playback" && len(endpoint.PlaybackTargets) > 0 {
			return endpoint.PlaybackTargets[0]
		}
	}
	return ""
}

type CommandStreamer struct {
	Environment []string
	Configure   func(*exec.Cmd)
}

func (s CommandStreamer) Capture(ctx context.Context, target string, output io.Writer) error {
	command := exec.CommandContext(ctx, "parec", "--raw", "--device="+target, "--format=s16le", "--rate=48000", "--channels=1")
	if s.Configure != nil {
		s.Configure(command)
	}
	command.Env = s.Environment
	command.WaitDelay = commandWaitDelay
	command.Stdout = output
	command.Stderr = io.Discard
	return command.Run()
}

func (s CommandStreamer) Playback(ctx context.Context, target string, input io.Reader) error {
	command := exec.CommandContext(ctx, "pacat", "--raw", "--playback", "--device="+target, "--format=s16le", "--rate=48000", "--channels=2")
	if s.Configure != nil {
		s.Configure(command)
	}
	command.Env = s.Environment
	command.WaitDelay = commandWaitDelay
	command.Stdin = bufio.NewReader(input)
	command.Stderr = io.Discard
	return command.Run()
}
