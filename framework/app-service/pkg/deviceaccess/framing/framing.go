// Package framing implements the length-prefixed JSON frames spoken on the
// node-local device access socket. It depends only on the standard library so
// host components built against older API modules can use it.
package framing

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const MaxSize = 1 << 20

var ErrTooLarge = errors.New("device access frame exceeds maximum size")

// Write writes one length-prefixed JSON value.
func Write(w io.Writer, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal device access frame: %w", err)
	}
	if len(payload) > MaxSize {
		return fmt.Errorf("%w: %d bytes", ErrTooLarge, len(payload))
	}

	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if err := writeAll(w, header[:]); err != nil {
		return fmt.Errorf("write device access frame header: %w", err)
	}
	if err := writeAll(w, payload); err != nil {
		return fmt.Errorf("write device access frame payload: %w", err)
	}
	return nil
}

func writeAll(w io.Writer, payload []byte) error {
	for len(payload) > 0 {
		written, err := w.Write(payload)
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

// Read reads one length-prefixed JSON value of at most MaxSize bytes.
func Read(r io.Reader, value any) error {
	return ReadLimit(r, value, MaxSize)
}

// ReadLimit reads one length-prefixed JSON value of at most limit bytes. The
// buffer grows with the bytes actually received, so a peer cannot make the
// reader allocate a frame by only declaring its length.
func ReadLimit(r io.Reader, value any, limit uint32) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return fmt.Errorf("read device access frame header: %w", err)
	}

	size := binary.BigEndian.Uint32(header[:])
	if size > limit {
		return fmt.Errorf("%w: %d bytes", ErrTooLarge, size)
	}
	var payload bytes.Buffer
	if _, err := io.CopyN(&payload, r, int64(size)); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("read device access frame payload: %w", err)
	}
	if err := json.Unmarshal(payload.Bytes(), value); err != nil {
		return fmt.Errorf("unmarshal device access frame: %w", err)
	}
	return nil
}
