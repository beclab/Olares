package deviceaccess

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestWatchAuthorizationsConsumesSnapshot(t *testing.T) {
	client, server := net.Pipe()
	serverErr := make(chan error, 1)
	go func() {
		defer server.Close()
		var request Request
		if err := ReadFrame(server, &request); err != nil {
			serverErr <- err
			return
		}
		if request.Operation != OperationAuthorizeWatch || request.Token != "token" {
			serverErr <- errors.New("unexpected watch request")
			return
		}
		serverErr <- WriteFrame(server, Response{
			SchemaVersion: SchemaVersion, Type: MessageTypeAuthorizationSnapshot,
			Revision: "sha256:test", Capabilities: []Capability{{Ref: "audio-1", Direction: "capture", Ticket: "ticket"}},
		})
	}()

	stop := errors.New("snapshot consumed")
	err := watchAuthorizationConnection(context.Background(), client, "token", func(response Response) error {
		if response.Revision != "sha256:test" || len(response.Capabilities) != 1 {
			t.Fatalf("unexpected snapshot: %#v", response)
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("WatchAuthorizations error = %v, want sentinel", err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}
