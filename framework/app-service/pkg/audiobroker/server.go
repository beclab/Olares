package audiobroker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type AuthorizationFetcher interface {
	Fetch(context.Context, string) (BluetoothAudioAuthorizationsResponse, error)
}

type Streamer interface {
	Capture(context.Context, string, io.Writer) error
	Playback(context.Context, string, io.Reader) error
}

type Server struct {
	SocketPath string
	Fetcher    AuthorizationFetcher
	Endpoints  func() []Endpoint
	Streamer   Streamer
}

func (s *Server) Serve(ctx context.Context) error {
	if s.SocketPath == "" || s.Fetcher == nil || s.Endpoints == nil || s.Streamer == nil {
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
		go s.handle(ctx, connection)
	}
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
	if request.Token == "" {
		writeBrokerResponse(connection, BrokerResponse{Error: "token is required"})
		return
	}
	authorization, err := s.Fetcher.Fetch(ctx, request.Token)
	if err != nil {
		writeBrokerResponse(connection, BrokerResponse{Error: "authorize request: " + err.Error()})
		return
	}
	if request.Operation == OperationList {
		writeBrokerResponse(connection, BrokerResponse{OK: true, Authorization: &authorization})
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
	capability, allowed := authorizedCapability(authorization.Capabilities, request.Ref, direction)
	if !allowed {
		writeBrokerResponse(connection, BrokerResponse{Error: "capability is not authorized"})
		return
	}
	target := endpointTarget(s.Endpoints(), capability, direction)
	if target == "" {
		writeBrokerResponse(connection, BrokerResponse{Error: "authorized endpoint is not active"})
		return
	}
	if err := writeBrokerResponse(connection, BrokerResponse{OK: true}); err != nil {
		return
	}
	_ = connection.SetDeadline(time.Time{})
	if request.Operation == OperationCapture {
		_ = s.Streamer.Capture(ctx, target, connection)
		return
	}
	_ = s.Streamer.Playback(ctx, target, io.MultiReader(decoder.Buffered(), connection))
}

func writeBrokerResponse(writer io.Writer, response BrokerResponse) error {
	return json.NewEncoder(writer).Encode(response)
}

func authorizedCapability(capabilities []BluetoothAudioCapabilityAuthorization, ref, direction string) (BluetoothAudioCapabilityAuthorization, bool) {
	for _, capability := range capabilities {
		if capability.Ref == ref && capability.Direction == direction {
			return capability, true
		}
	}
	return BluetoothAudioCapabilityAuthorization{}, false
}

func endpointTarget(endpoints []Endpoint, capability BluetoothAudioCapabilityAuthorization, direction string) string {
	for _, endpoint := range endpoints {
		if endpoint.Adapter != capability.Adapter || normalizeAddress(endpoint.Address) != normalizeAddress(capability.Address) || !endpoint.Online || !endpoint.Selectable {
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

type HTTPAuthorizationFetcher struct {
	URL    string
	Client *http.Client
}

func (f HTTPAuthorizationFetcher) Fetch(ctx context.Context, token string) (BluetoothAudioAuthorizationsResponse, error) {
	client := f.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return BluetoothAudioAuthorizationsResponse{}, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return BluetoothAudioAuthorizationsResponse{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return BluetoothAudioAuthorizationsResponse{}, fmt.Errorf("authorization HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	var result BluetoothAudioAuthorizationsResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return BluetoothAudioAuthorizationsResponse{}, err
	}
	return result, nil
}

type CommandStreamer struct {
	Environment []string
}

func (s CommandStreamer) Capture(ctx context.Context, target string, output io.Writer) error {
	command := exec.CommandContext(ctx, "parec", "--raw", "--device="+target, "--format=s16le", "--rate=48000", "--channels=1")
	command.Env = s.Environment
	command.Stdout = output
	command.Stderr = io.Discard
	return command.Run()
}

func (s CommandStreamer) Playback(ctx context.Context, target string, input io.Reader) error {
	command := exec.CommandContext(ctx, "pacat", "--raw", "--playback", "--device="+target, "--format=s16le", "--rate=48000", "--channels=2")
	command.Env = s.Environment
	command.Stdin = bufio.NewReader(input)
	command.Stderr = io.Discard
	return command.Run()
}
