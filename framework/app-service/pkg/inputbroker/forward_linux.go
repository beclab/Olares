//go:build linux

package inputbroker

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type inputEvent struct {
	Time  unix.Timeval
	Type  uint16
	Code  uint16
	Value int32
}

var supportedKeys = codeSet(supportedKeyCodes())
var supportedAxes = codeSet(supportedAxisCodes())

func codeSet(codes []uint16) map[uint16]struct{} {
	result := make(map[uint16]struct{}, len(codes))
	for _, code := range codes {
		result[code] = struct{}{}
	}
	return result
}

func forwardEvents(ctx context.Context, slot *Slot, path string) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open physical input %s: %w", path, err)
	}
	defer unix.Close(fd)
	size := int(unsafe.Sizeof(inputEvent{}))
	buffer := make([]byte, size*32)
	for {
		if ctx.Err() != nil {
			return nil
		}
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN | unix.POLLERR | unix.POLLHUP}}
		if _, err := unix.Poll(poll, 500); err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return err
		}
		if poll[0].Revents&(unix.POLLERR|unix.POLLHUP) != 0 {
			return fmt.Errorf("physical input %s disconnected", path)
		}
		if poll[0].Revents&unix.POLLIN == 0 {
			continue
		}
		n, err := unix.Read(fd, buffer)
		if err != nil {
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
				continue
			}
			return err
		}
		if n == 0 {
			return io.EOF
		}
		for offset := 0; offset+size <= n; offset += size {
			raw := buffer[offset : offset+size]
			if supportedInputEvent(raw) {
				if err := slot.Write(raw); err != nil {
					return fmt.Errorf("write slot %d: %w", slot.Index, err)
				}
			}
		}
	}
}

func supportedInputEvent(raw []byte) bool {
	if len(raw) != int(unsafe.Sizeof(inputEvent{})) {
		return false
	}
	offset := int(unsafe.Offsetof(inputEvent{}.Type))
	eventType := binary.LittleEndian.Uint16(raw[offset:])
	code := binary.LittleEndian.Uint16(raw[offset+2:])
	switch eventType {
	case evSyn:
		return true
	case evKey:
		_, ok := supportedKeys[code]
		return ok
	case evAbs:
		_, ok := supportedAxes[code]
		return ok
	default:
		return false
	}
}

func resetSlot(slot *Slot) {
	if slot == nil {
		return
	}
	for code := range supportedKeys {
		_ = writeInputEvent(slot, evKey, code, 0)
	}
	for code := range supportedAxes {
		_ = writeInputEvent(slot, evAbs, code, 0)
	}
	_ = writeInputEvent(slot, evSyn, 0, 0)
}

func writeInputEvent(slot *Slot, eventType, code uint16, value int32) error {
	event := inputEvent{Time: unix.NsecToTimeval(time.Now().UnixNano()), Type: eventType, Code: code, Value: value}
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&event)), int(unsafe.Sizeof(event)))
	return slot.Write(raw)
}
