// Package bindings carries the set of audio stream bindings that are currently
// authorized on a node from the device access agent to the host audio broker.
// The broker uses it to revoke established streams without waiting for the
// ticket that opened them to expire.
package bindings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/framing"
)

const (
	SchemaVersion       = 1
	OperationWatch      = "audio.bindings.watch"
	MessageTypeSnapshot = "audio.bindings.snapshot"
	MessageTypeError    = "error"
)

type Request struct {
	SchemaVersion int    `json:"schemaVersion"`
	Operation     string `json:"operation"`
}

// Snapshot is always the complete set of active bindings on the node. Node is
// the Kubernetes node name the agent signs tickets for; the host broker cannot
// derive it reliably from its own hostname.
type Snapshot struct {
	SchemaVersion int       `json:"schemaVersion"`
	Type          string    `json:"type"`
	Node          string    `json:"node,omitempty"`
	Bindings      []string  `json:"bindings"`
	Time          time.Time `json:"time"`
	Message       string    `json:"message,omitempty"`
}

// Key identifies one authorized audio direction held by one Pod. Any change to
// the holder Pod or its holder epoch yields a different key, so streams opened
// under a previous holder are revoked. The key is a digest because the
// snapshot is readable by any client of the node-local socket.
func Key(namespace, podUID, sessionRef string, holderEpoch int64, ref, direction string) string {
	digest := sha256.Sum256([]byte(strings.Join([]string{
		namespace, podUID, sessionRef, strconv.FormatInt(holderEpoch, 10), ref, direction,
	}, "\x00")))
	return hex.EncodeToString(digest[:])
}

// Watch connects to the agent and calls consume for every snapshot until the
// connection fails or ctx is canceled.
func Watch(ctx context.Context, socket string, consume func(Snapshot)) error {
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("connect to device access agent: %w", err)
	}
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
	if err := framing.Write(connection, Request{SchemaVersion: SchemaVersion, Operation: OperationWatch}); err != nil {
		return err
	}
	for {
		var snapshot Snapshot
		if err := framing.Read(connection, &snapshot); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if snapshot.SchemaVersion != SchemaVersion {
			return fmt.Errorf("unsupported audio bindings schema version %d", snapshot.SchemaVersion)
		}
		switch snapshot.Type {
		case MessageTypeSnapshot:
			if snapshot.Node == "" {
				return errors.New("audio bindings snapshot has no node name")
			}
			consume(snapshot)
		case MessageTypeError:
			return errors.New(snapshot.Message)
		default:
			return fmt.Errorf("unsupported audio bindings message type %q", snapshot.Type)
		}
	}
}
