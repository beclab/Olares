package deviceaccess

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/bindings"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func newLimitTestAgent(t *testing.T, directory string, config AgentServerConfig) (*AgentServer, PodIdentity) {
	t.Helper()
	identity := PodIdentity{Namespace: "demo-alice", PodName: "demo-1", PodUID: types.UID("pod-uid")}
	store := NewGrantStore()
	store.Upsert(&appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: "dag-1", Namespace: identity.Namespace},
		Spec:       appv1alpha1.DeviceAccessGrantSpec{PodName: identity.PodName, PodUID: identity.PodUID, Node: "node-a"},
	})
	config.NodeName = "node-a"
	config.SocketPath = filepath.Join(directory, "agent.sock")
	config.PrivateKeyPath = filepath.Join(directory, "state", "ticket.key")
	config.PublicKeyPath = filepath.Join(directory, "runtime", "ticket.pub")
	config.Heartbeat = time.Hour
	server, err := NewAgentServer(config, staticIdentityReviewer{identity: identity}, store)
	if err != nil {
		t.Fatal(err)
	}
	return server, identity
}

func openWatch(t *testing.T, ctx context.Context, server *AgentServer, request any) (net.Conn, Response) {
	t.Helper()
	client, agent := net.Pipe()
	go server.handleConnection(ctx, agent)
	if err := WriteFrame(client, request); err != nil {
		t.Fatal(err)
	}
	var response Response
	if err := ReadFrame(client, &response); err != nil {
		t.Fatal(err)
	}
	return client, response
}

func TestAgentLimitsConnectionsPerPodAndReleasesOnHangUp(t *testing.T) {
	server, _ := newLimitTestAgent(t, t.TempDir(), AgentServerConfig{MaxConnectionsPerPod: 1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watch := Request{SchemaVersion: SchemaVersion, Operation: OperationAuthorizeWatch, Resource: ResourceBluetoothAudio, Token: "token"}

	first, response := openWatch(t, ctx, server, watch)
	if response.Type != MessageTypeAuthorizationSnapshot {
		t.Fatalf("first watch: %#v", response)
	}
	second, response := openWatch(t, ctx, server, watch)
	_ = second.Close()
	if response.Type != MessageTypeError || response.Code != ErrorCodeExhausted || !response.Retryable {
		t.Fatalf("second watch from the same Pod was not refused as retryable: %#v", response)
	}

	_ = first.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		third, response := openWatch(t, ctx, server, watch)
		_ = third.Close()
		if response.Type == MessageTypeAuthorizationSnapshot {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot was not released after the client hung up: %#v", response)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAgentLimitsTokenlessBindingsWatches(t *testing.T) {
	server, _ := newLimitTestAgent(t, t.TempDir(), AgentServerConfig{MaxBindingsWatches: 1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watch := bindings.Request{SchemaVersion: bindings.SchemaVersion, Operation: bindings.OperationWatch}

	first, _ := openWatch(t, ctx, server, watch)
	defer first.Close()
	second, response := openWatch(t, ctx, server, watch)
	_ = second.Close()
	if response.Type != MessageTypeError || response.Code != ErrorCodeExhausted {
		t.Fatalf("second bindings watch was not refused: %#v", response)
	}
}

func TestAgentDropsWatchClientThatStopsReading(t *testing.T) {
	server, _ := newLimitTestAgent(t, t.TempDir(), AgentServerConfig{WriteTimeout: 50 * time.Millisecond})
	client, agent := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() {
		server.handleConnection(context.Background(), agent)
		close(done)
	}()
	if err := WriteFrame(client, bindings.Request{SchemaVersion: bindings.SchemaVersion, Operation: bindings.OperationWatch}); err != nil {
		t.Fatal(err)
	}
	// The client never reads, so the agent's first snapshot write blocks.
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler stayed blocked on a client that stopped reading")
	}
}

func TestAgentRejectsOversizedRequestWithoutReadingIt(t *testing.T) {
	server, _ := newLimitTestAgent(t, t.TempDir(), AgentServerConfig{})
	client, agent := net.Pipe()
	defer client.Close()
	go server.handleConnection(context.Background(), agent)
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], MaxRequestSize+1)
	if _, err := client.Write(header[:]); err != nil {
		t.Fatal(err)
	}
	var response Response
	if err := ReadFrame(client, &response); err != nil {
		t.Fatal(err)
	}
	if response.Type != MessageTypeError || response.Code != ErrorCodeInvalidRequest {
		t.Fatalf("oversized request was not rejected: %#v", response)
	}
}

func TestReadFrameLimitHandlesTruncatedPayload(t *testing.T) {
	var frame bytes.Buffer
	_ = binary.Write(&frame, binary.BigEndian, uint32(60<<10))
	frame.WriteString(`{"schemaVersion":1`)
	var request Request
	err := ReadFrameLimit(&frame, &request, MaxRequestSize)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated frame error = %v, want unexpected EOF", err)
	}
	frame.Reset()
	_ = binary.Write(&frame, binary.BigEndian, uint32(MaxFrameSize))
	if err := ReadFrameLimit(&frame, &request, MaxRequestSize); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("over-limit frame error = %v", err)
	}
}

func TestAgentSocketIsNotWorldWritableAndCapsConnections(t *testing.T) {
	// Unix socket paths are short; t.TempDir can exceed the limit on macOS.
	directory, err := os.MkdirTemp("/tmp", "da")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(directory)
	server, _ := newLimitTestAgent(t, directory, AgentServerConfig{MaxConnections: 1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- server.Run(ctx) }()

	var info os.FileInfo
	for deadline := time.Now().Add(2 * time.Second); ; {
		if info, err = os.Stat(server.config.SocketPath); err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o660 {
		t.Fatalf("socket mode = %o, want 660", mode)
	}

	// An idle client holds the only slot while the agent waits for its request.
	idle, err := net.Dial("unix", server.config.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	time.Sleep(50 * time.Millisecond)
	extra, err := net.Dial("unix", server.config.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	_ = extra.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := extra.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("connection over the limit was not closed: %v", err)
	}

	cancel()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
}
