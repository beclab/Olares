package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

const (
	deviceAccessSchemaVersion                = 1
	deviceAccessSessionEventOperation        = "bluetooth.session.event"
	deviceAccessSessionAcceptedType          = "bluetooth.session.accepted"
	deviceAccessErrorType                    = "error"
	deviceAccessMaximumFrameSize      uint32 = 1 << 20
)

// These envelopes intentionally contain only the node-agent wire fields used
// by this sidecar. Keeping this tiny client independent of the Kubernetes
// implementation prevents the proxy image from pulling the controller stack.
type deviceAccessRequest struct {
	SchemaVersion int       `json:"schemaVersion"`
	Operation     string    `json:"operation"`
	Token         string    `json:"token"`
	Sequence      int64     `json:"sequence,omitempty"`
	Action        string    `json:"action,omitempty"`
	AdapterRef    string    `json:"adapterRef,omitempty"`
	Adapter       string    `json:"adapter,omitempty"`
	Address       string    `json:"address,omitempty"`
	ObjectPath    string    `json:"objectPath,omitempty"`
	RequestedAt   time.Time `json:"requestedAt,omitempty"`
}

type deviceAccessResponse struct {
	SchemaVersion    int    `json:"schemaVersion"`
	Type             string `json:"type"`
	AcceptedSequence int64  `json:"acceptedSequence,omitempty"`
	Code             string `json:"code,omitempty"`
	Message          string `json:"message,omitempty"`
	Retryable        bool   `json:"retryable,omitempty"`
}

// agentRejection is a definitive answer from the agent. Unless the agent marks
// it retryable, resending the same event can never succeed.
type agentRejection struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *agentRejection) Error() string {
	if e.Code == "" {
		return e.Message
	}
	return e.Code + ": " + e.Message
}

func isPermanentReportError(err error) bool {
	var rejection *agentRejection
	return errors.As(err, &rejection) && !rejection.Retryable
}

func reportBluetoothSessionEvent(ctx context.Context, socket, token string, request deviceAccessRequest) error {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("connect to device access agent: %w", err)
	}
	defer connection.Close()

	request.SchemaVersion = deviceAccessSchemaVersion
	request.Operation = deviceAccessSessionEventOperation
	request.Token = token
	if err := writeDeviceAccessFrame(connection, request); err != nil {
		return err
	}
	var response deviceAccessResponse
	if err := readDeviceAccessFrame(connection, &response); err != nil {
		return err
	}
	if response.SchemaVersion != deviceAccessSchemaVersion {
		return fmt.Errorf("unsupported device access schema version %d", response.SchemaVersion)
	}
	if response.Type == deviceAccessErrorType {
		return &agentRejection{Code: response.Code, Message: response.Message, Retryable: response.Retryable}
	}
	if response.Type != deviceAccessSessionAcceptedType || response.AcceptedSequence != request.Sequence {
		return fmt.Errorf("unexpected Bluetooth session response %#v", response)
	}
	return nil
}

func writeDeviceAccessFrame(writer io.Writer, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal device access frame: %w", err)
	}
	if uint64(len(payload)) > uint64(deviceAccessMaximumFrameSize) {
		return fmt.Errorf("device access frame exceeds maximum size: %d bytes", len(payload))
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if err := writeAll(writer, header[:]); err != nil {
		return fmt.Errorf("write device access frame header: %w", err)
	}
	if err := writeAll(writer, payload); err != nil {
		return fmt.Errorf("write device access frame payload: %w", err)
	}
	return nil
}

func readDeviceAccessFrame(reader io.Reader, value any) error {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return fmt.Errorf("read device access frame header: %w", err)
	}
	size := binary.BigEndian.Uint32(header[:])
	if size > deviceAccessMaximumFrameSize {
		return fmt.Errorf("device access frame exceeds maximum size: %d bytes", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return fmt.Errorf("read device access frame payload: %w", err)
	}
	if err := json.Unmarshal(payload, value); err != nil {
		return fmt.Errorf("unmarshal device access frame: %w", err)
	}
	return nil
}

func writeAll(writer io.Writer, payload []byte) error {
	for len(payload) > 0 {
		written, err := writer.Write(payload)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		payload = payload[written:]
	}
	return nil
}
