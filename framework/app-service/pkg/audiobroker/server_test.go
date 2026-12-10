package audiobroker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/bindings"
	deviceaccessticket "github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/ticket"
)

func signedCaptureTicket(t *testing.T, node string) (ed25519.PublicKey, string) {
	return signedStreamTicket(t, node, "capture")
}

func signedStreamTicket(t *testing.T, node, direction string) (ed25519.PublicKey, string) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := deviceaccessticket.NewTicketClaims(deviceaccessticket.ClaimsInput{
		Node: node, Namespace: "app-owner", PodUID: "pod-uid", Workload: "app",
		AdapterRef: "bluetooth-a", Adapter: "hci0", Address: "80:E4:02:15:90:D0",
		Ref: "audio-a", Direction: direction, GrantRevision: "7", SessionRef: "bt-session", HolderEpoch: 1,
	}, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	signedTicket, err := deviceaccessticket.SignTicket(privateKey, claims)
	if err != nil {
		t.Fatal(err)
	}
	return publicKey, signedTicket
}

type blockingIOStreamer struct {
	entered chan string
}

func (s *blockingIOStreamer) Capture(_ context.Context, _ string, output io.Writer) error {
	s.entered <- "capture"
	_, err := output.Write(make([]byte, 64*1024))
	return err
}

func (s *blockingIOStreamer) Playback(_ context.Context, _ string, input io.Reader) error {
	s.entered <- "playback"
	_, err := io.Copy(io.Discard, input)
	return err
}

func TestBindingRevocationClosesBlockedStreamAndReleasesSlot(t *testing.T) {
	for _, direction := range []string{"capture", "playback"} {
		t.Run(direction, func(t *testing.T) {
			publicKey, signedTicket := signedStreamTicket(t, "node-a", direction)
			binding := bindings.Key("app-owner", "pod-uid", "bt-session", 1, "audio-a", direction)
			view := NewBindingView()
			view.Replace("node-a", []string{binding})
			streamer := &blockingIOStreamer{entered: make(chan string, 1)}
			endpoint := Endpoint{
				Adapter: "hci0", Address: "80:E4:02:15:90:D0", Directions: []string{direction},
				Online: true, Selectable: true,
			}
			if direction == "capture" {
				endpoint.CaptureTargets = []string{"source"}
			} else {
				endpoint.PlaybackTargets = []string{"sink"}
			}
			server := &Server{
				PublicKey: publicKey, Bindings: view, Streamer: streamer,
				Endpoints: func() []Endpoint { return []Endpoint{endpoint} },
			}
			client, broker := net.Pipe()
			defer client.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				server.handle(context.Background(), broker)
			}()
			if err := WriteControlMessage(client, BrokerRequest{
				Ticket: signedTicket, Operation: direction, Ref: "audio-a", Direction: direction,
			}); err != nil {
				t.Fatal(err)
			}
			var response BrokerResponse
			if err := json.NewDecoder(client).Decode(&response); err != nil {
				t.Fatal(err)
			}
			if !response.OK {
				t.Fatalf("stream rejected: %+v", response)
			}
			select {
			case got := <-streamer.entered:
				if got != direction {
					t.Fatalf("entered %q stream", got)
				}
			case <-time.After(time.Second):
				t.Fatal("stream did not start")
			}

			// Leave the client socket open and idle. The broker must close it when
			// the binding disappears instead of relying on the client to cancel.
			view.Replace("node-a", nil)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("revoked stream remained blocked on the client socket")
			}
			release, err := server.acquireStream(binding)
			if err != nil {
				t.Fatalf("revoked stream slot was not released: %v", err)
			}
			release()
		})
	}
}

func TestAuthorizeStreamWithTicket(t *testing.T) {
	publicKey, signedTicket := signedCaptureTicket(t, "node-a")
	server := &Server{PublicKey: publicKey}
	capability, binding, node, err := server.authorizeStream(BrokerRequest{Ticket: signedTicket, Ref: "audio-a"}, "capture")
	if err != nil {
		t.Fatal(err)
	}
	if capability.Adapter != "hci0" || capability.Address != "80:E4:02:15:90:D0" || capability.Ticket != signedTicket || node != "node-a" {
		t.Fatalf("capability=%+v node=%q", capability, node)
	}
	if want := bindings.Key("app-owner", "pod-uid", "bt-session", 1, "audio-a", "capture"); binding != want {
		t.Fatalf("binding=%q want %q", binding, want)
	}
}

func TestHandleRejectsTicketForAnotherNode(t *testing.T) {
	publicKey, signedTicket := signedCaptureTicket(t, "node-a")
	view := NewBindingView()
	view.Replace("node-b", []string{bindings.Key("app-owner", "pod-uid", "bt-session", 1, "audio-a", "capture")})
	streamer := &recordingStreamer{}
	server := &Server{
		PublicKey: publicKey, Bindings: view, Streamer: streamer,
		Endpoints: func() []Endpoint {
			return []Endpoint{{Adapter: "hci0", Address: "80:E4:02:15:90:D0", Directions: []string{"capture"}, Online: true, Selectable: true, CaptureTargets: []string{"source"}}}
		},
	}
	client, broker := net.Pipe()
	defer client.Close()
	go server.handle(context.Background(), broker)
	if err := WriteControlMessage(client, BrokerRequest{Ticket: signedTicket, Operation: OperationCapture, Ref: "audio-a", Direction: "capture"}); err != nil {
		t.Fatal(err)
	}
	var response BrokerResponse
	if err := json.NewDecoder(client).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.OK || !strings.Contains(response.Error, "node") || streamer.captureTarget != "" {
		t.Fatalf("ticket for another node was accepted: %+v", response)
	}
}

func TestHandleResolvesInactiveAuthorizedEndpoint(t *testing.T) {
	publicKey, signedTicket := signedCaptureTicket(t, "node-a")
	binding := bindings.Key("app-owner", "pod-uid", "bt-session", 1, "audio-a", "capture")
	view := NewBindingView()
	view.Replace("node-a", []string{binding})
	streamer := &recordingStreamer{captureCalled: make(chan string, 1)}
	resolved := false
	server := &Server{
		PublicKey: publicKey, Bindings: view, Streamer: streamer,
		Endpoints: func() []Endpoint {
			return []Endpoint{{Adapter: "hci0", Address: "80:E4:02:15:90:D0", Directions: []string{"capture"}, Online: true, Selectable: true}}
		},
		ResolveTarget: func(_ context.Context, capability BluetoothAudioCapabilityAuthorization, direction string) (string, error) {
			resolved = true
			if capability.Address != "80:E4:02:15:90:D0" || direction != "capture" {
				t.Fatalf("capability=%+v direction=%q", capability, direction)
			}
			return "activated-source", nil
		},
	}
	client, broker := net.Pipe()
	defer client.Close()
	go server.handle(context.Background(), broker)
	if err := WriteControlMessage(client, BrokerRequest{Ticket: signedTicket, Operation: OperationCapture, Ref: "audio-a", Direction: "capture"}); err != nil {
		t.Fatal(err)
	}
	var response BrokerResponse
	if err := json.NewDecoder(client).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if !response.OK || !resolved {
		t.Fatalf("response=%+v resolved=%v", response, resolved)
	}
	select {
	case target := <-streamer.captureCalled:
		if target != "activated-source" {
			t.Fatalf("capture target=%q", target)
		}
	case <-time.After(time.Second):
		t.Fatal("capture stream was not started")
	}
}

func TestBindingViewRevokesRemovedBinding(t *testing.T) {
	view := NewBindingView()
	view.Replace("node-a", []string{"a", "b"})
	if !view.WaitActive(context.Background(), "a", time.Second) {
		t.Fatal("binding a was not active")
	}
	revoked := make(chan struct{})
	go view.RevokeWhenInactive(context.Background(), "a", func() { close(revoked) })
	view.Replace("node-a", []string{"b"})
	select {
	case <-revoked:
	case <-time.After(time.Second):
		t.Fatal("removed binding was not revoked")
	}
}

func TestBindingViewKeepsStreamAcrossRefreshes(t *testing.T) {
	view := NewBindingView()
	view.Replace("node-a", []string{"a"})
	ctx, cancel := context.WithCancel(context.Background())
	revoked := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		view.RevokeWhenInactive(ctx, "a", func() { close(revoked) })
	}()
	for i := 0; i < 3; i++ {
		view.Replace("node-a", []string{"a", "other"})
	}
	cancel()
	<-done
	select {
	case <-revoked:
		t.Fatal("refreshed binding was revoked")
	default:
	}
}

func TestBindingViewStaleSnapshotAuthorizesNothing(t *testing.T) {
	now := time.Now()
	view := NewBindingView()
	view.Now = func() time.Time { return now }
	view.Replace("node-a", []string{"a"})
	now = now.Add(DefaultBindingStaleAfter + time.Second)
	if view.WaitActive(context.Background(), "a", 10*time.Millisecond) {
		t.Fatal("stale view authorized a stream")
	}
	revoked := make(chan struct{})
	go view.RevokeWhenInactive(context.Background(), "a", func() { close(revoked) })
	select {
	case <-revoked:
	case <-time.After(time.Second):
		t.Fatal("stale view did not revoke the stream")
	}
}

func TestBindingViewWaitsForLateSnapshot(t *testing.T) {
	view := NewBindingView()
	go func() {
		time.Sleep(20 * time.Millisecond)
		view.Replace("node-a", []string{"a"})
	}()
	if !view.WaitActive(context.Background(), "a", time.Second) {
		t.Fatal("binding pushed shortly after the request was not accepted")
	}
}

func TestAuthorizeStreamRejectsTicketScopeMismatch(t *testing.T) {
	publicKey, signedTicket := signedCaptureTicket(t, "node-a")
	server := &Server{PublicKey: publicKey}
	if _, _, _, err := server.authorizeStream(BrokerRequest{Ticket: signedTicket, Ref: "audio-a"}, "playback"); err == nil {
		t.Fatal("capture ticket authorized playback")
	}
}

func TestAuthorizeStreamRequiresTicket(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{PublicKey: publicKey}
	if _, _, _, err := server.authorizeStream(BrokerRequest{Ref: "audio-a"}, "capture"); err == nil {
		t.Fatal("request without a ticket was authorized")
	}
}

type recordingStreamer struct {
	captureTarget  string
	playbackTarget string
	captureCalled  chan string
}

func (s *recordingStreamer) Capture(_ context.Context, target string, _ io.Writer) error {
	s.captureTarget = target
	if s.captureCalled != nil {
		s.captureCalled <- target
	}
	return nil
}

func (s *recordingStreamer) Playback(_ context.Context, target string, _ io.Reader) error {
	s.playbackTarget = target
	return nil
}

func TestEndpointTargetRequiresMatchingAuthorizedDevice(t *testing.T) {
	capability := BluetoothAudioCapabilityAuthorization{Adapter: "hci0", Address: "80:E4:02:15:90:D0", Direction: "capture"}
	endpoints := []Endpoint{
		{Adapter: "hci1", Address: capability.Address, Directions: []string{"capture"}, Online: true, Selectable: true, CaptureTargets: []string{"wrong-adapter"}},
		{Adapter: "hci0", Address: "00:00:00:00:00:01", Directions: []string{"capture"}, Online: true, Selectable: true, CaptureTargets: []string{"wrong-device"}},
		{Adapter: "hci0", Address: capability.Address, Directions: []string{"capture"}, Online: true, Selectable: true, CaptureTargets: []string{"authorized-source"}},
	}
	if target := EndpointTarget(endpoints, capability, "capture"); target != "authorized-source" {
		t.Fatalf("target=%q", target)
	}
}

func TestEndpointTargetRequiresDirectionOfEndpoint(t *testing.T) {
	capability := BluetoothAudioCapabilityAuthorization{Adapter: "hci0", Address: "80:E4:02:15:90:D0", Direction: "capture"}
	endpoints := []Endpoint{
		{Adapter: "hci0", Address: capability.Address, Directions: []string{"playback"}, Online: true, Selectable: true, CaptureTargets: []string{"stale-source"}, PlaybackTargets: []string{"sink"}},
	}
	if target := EndpointTarget(endpoints, capability, "capture"); target != "" {
		t.Fatalf("capture target=%q, want none for a playback-only endpoint", target)
	}
	if target := EndpointTarget(endpoints, capability, "playback"); target != "sink" {
		t.Fatalf("playback target=%q", target)
	}
}

func TestEndpointTargetRejectsStaleTargetForOppositeDirection(t *testing.T) {
	capability := BluetoothAudioCapabilityAuthorization{Adapter: "hci0", Address: "80:E4:02:15:90:D0"}
	endpoints := []Endpoint{
		{Adapter: "hci0", Address: "80_E4_02_15_90_D0", Directions: []string{"capture"}, Online: true, Selectable: true, CaptureTargets: []string{"source"}, PlaybackTargets: []string{"stale-sink"}},
	}
	if target := EndpointTarget(endpoints, capability, "playback"); target != "" {
		t.Fatalf("playback target=%q, want none for a capture-only endpoint", target)
	}
	if target := EndpointTarget(endpoints, capability, "capture"); target != "source" {
		t.Fatalf("capture target=%q, want source", target)
	}
}

func TestServerLimitsStreams(t *testing.T) {
	server := &Server{MaxStreams: 1}
	releaseFirst, err := server.acquireStream("binding-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.acquireStream("binding-a"); err == nil || !strings.Contains(err.Error(), "already active") {
		t.Fatalf("duplicate stream error=%v", err)
	}
	if _, err := server.acquireStream("binding-b"); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("stream limit error=%v", err)
	}
	releaseFirst()
	releaseSecond, err := server.acquireStream("binding-b")
	if err != nil {
		t.Fatalf("released stream slot was not reusable: %v", err)
	}
	releaseSecond()
}

func TestHandleSafelyRecoversEndpointPanic(t *testing.T) {
	publicKey, signedTicket := signedCaptureTicket(t, "node-a")
	binding := bindings.Key("app-owner", "pod-uid", "bt-session", 1, "audio-a", "capture")
	view := NewBindingView()
	view.Replace("node-a", []string{binding})
	server := &Server{
		PublicKey: publicKey,
		Bindings:  view,
		Streamer:  &recordingStreamer{},
		Endpoints: func() []Endpoint { panic("broken endpoint provider") },
	}
	client, broker := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.handleSafely(context.Background(), broker)
	}()
	if err := WriteControlMessage(client, BrokerRequest{Ticket: signedTicket, Operation: OperationCapture, Ref: "audio-a", Direction: "capture"}); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(time.Second))
	var response BrokerResponse
	if err := json.NewDecoder(client).Decode(&response); err == nil {
		t.Fatalf("panicking handler unexpectedly returned a response: %+v", response)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("panicking handler did not exit")
	}
}
