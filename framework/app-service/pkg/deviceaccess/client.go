package deviceaccess

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// WatchAuthorizations connects to the node-local agent and calls consume for
// every complete authorization snapshot. It returns when the connection is
// interrupted, the agent rejects the request, or ctx is canceled.
func WatchAuthorizations(ctx context.Context, socket, token string, consume func(Response) error) error {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("connect to device access agent: %w", err)
	}
	return watchAuthorizationConnection(ctx, connection, token, consume)
}

func watchAuthorizationConnection(ctx context.Context, connection net.Conn, token string, consume func(Response) error) error {
	defer connection.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = connection.Close()
		case <-done:
		}
	}()
	if err := WriteFrame(connection, Request{
		SchemaVersion: SchemaVersion, Operation: OperationAuthorizeWatch,
		Resource: ResourceBluetoothAudio, Token: token,
	}); err != nil {
		return err
	}
	for {
		var response Response
		if err := ReadFrame(connection, &response); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if response.SchemaVersion != SchemaVersion {
			return fmt.Errorf("unsupported device access schema version %d", response.SchemaVersion)
		}
		switch response.Type {
		case MessageTypeHeartbeat:
			continue
		case MessageTypeError:
			if response.Message == "" {
				response.Message = response.Code
			}
			return errors.New(response.Message)
		case MessageTypeAuthorizationSnapshot:
			if err := consume(response); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported device access response type %q", response.Type)
		}
	}
}

// ReportBluetoothSessionEvent submits one idempotent BlueZ operation to the
// node-local agent and waits until the sequence is accepted.
func ReportBluetoothSessionEvent(ctx context.Context, socket, token string, request Request) error {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("connect to device access agent: %w", err)
	}
	defer connection.Close()
	request.SchemaVersion = SchemaVersion
	request.Operation = OperationBluetoothSessionEvent
	request.Token = token
	if err := WriteFrame(connection, request); err != nil {
		return err
	}
	var response Response
	if err := ReadFrame(connection, &response); err != nil {
		return err
	}
	if response.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported device access schema version %d", response.SchemaVersion)
	}
	if response.Type == MessageTypeError {
		if response.Message == "" {
			response.Message = response.Code
		}
		return errors.New(response.Message)
	}
	if response.Type != MessageTypeSessionAccepted || response.AcceptedSequence != request.Sequence {
		return fmt.Errorf("unexpected Bluetooth session response %#v", response)
	}
	return nil
}
