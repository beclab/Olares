//go:build linux

package inputbroker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
	uiDevSetup   = 0x405c5503
	uiAbsSetup   = 0x401c5504
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetAbsBit  = 0x40045567

	evSyn = 0
	evKey = 1
	evAbs = 3

	busVirtual = 0x06

	btnSouth     = 0x130
	btnEast      = 0x131
	btnC         = 0x132
	btnNorth     = 0x133
	btnWest      = 0x134
	btnZ         = 0x135
	btnTL        = 0x136
	btnTR        = 0x137
	btnTL2       = 0x138
	btnTR2       = 0x139
	btnSelect    = 0x13a
	btnStart     = 0x13b
	btnMode      = 0x13c
	btnThumbL    = 0x13d
	btnThumbR    = 0x13e
	btnDPadUp    = 0x220
	btnDPadDown  = 0x221
	btnDPadLeft  = 0x222
	btnDPadRight = 0x223

	absX     = 0x00
	absY     = 0x01
	absZ     = 0x02
	absRX    = 0x03
	absRY    = 0x04
	absRZ    = 0x05
	absHat0X = 0x10
	absHat0Y = 0x11
)

type inputID struct {
	BusType uint16
	Vendor  uint16
	Product uint16
	Version uint16
}

type uinputSetup struct {
	ID           inputID
	Name         [80]byte
	FFEffectsMax uint32
}

type inputAbsInfo struct {
	Value, Minimum, Maximum, Fuzz, Flat, Resolution int32
}

type uinputAbsSetup struct {
	Code    uint16
	_       uint16
	AbsInfo inputAbsInfo
}

func newPool(count int, deviceDir string) (*Pool, error) {
	if err := os.MkdirAll(deviceDir, 0755); err != nil {
		return nil, err
	}
	pool := &Pool{}
	for index := 0; index < count; index++ {
		slot, err := createSlot(index, deviceDir)
		if err != nil {
			_ = pool.Close()
			return nil, err
		}
		pool.Slots = append(pool.Slots, slot)
	}
	return pool, nil
}

func createSlot(index int, deviceDir string) (*Slot, error) {
	file, err := os.OpenFile("/dev/uinput", os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/uinput: %w", err)
	}
	fail := func(err error) (*Slot, error) { _ = file.Close(); return nil, err }
	for _, eventType := range []int{evSyn, evKey, evAbs} {
		if err := ioctlInt(file.Fd(), uiSetEvBit, eventType); err != nil {
			return fail(err)
		}
	}
	for _, code := range supportedKeyCodes() {
		if err := ioctlInt(file.Fd(), uiSetKeyBit, int(code)); err != nil {
			return fail(err)
		}
	}
	for _, code := range supportedAxisCodes() {
		if err := ioctlInt(file.Fd(), uiSetAbsBit, int(code)); err != nil {
			return fail(err)
		}
		minimum, maximum := int32(-32768), int32(32767)
		if code == absZ || code == absRZ {
			minimum, maximum = 0, 255
		}
		if code == absHat0X || code == absHat0Y {
			minimum, maximum = -1, 1
		}
		setup := uinputAbsSetup{Code: code, AbsInfo: inputAbsInfo{Minimum: minimum, Maximum: maximum}}
		if err := ioctlPointer(file.Fd(), uiAbsSetup, unsafe.Pointer(&setup)); err != nil {
			return fail(fmt.Errorf("configure axis %d: %w", code, err))
		}
	}
	name := fmt.Sprintf("Olares Virtual Gamepad Slot %d", index)
	setup := uinputSetup{ID: inputID{BusType: busVirtual, Vendor: 0x1d6b, Product: uint16(0x1000 + index), Version: 1}}
	copy(setup.Name[:], name)
	if err := ioctlPointer(file.Fd(), uiDevSetup, unsafe.Pointer(&setup)); err != nil {
		return fail(err)
	}
	before := inputEvents()
	if err := ioctlNoArg(file.Fd(), uiDevCreate); err != nil {
		return fail(err)
	}
	eventPath, err := waitForEvent(name, before, 3*time.Second)
	if err != nil {
		_ = ioctlNoArg(file.Fd(), uiDevDestroy)
		return fail(err)
	}
	hostPath := filepath.Join(deviceDir, fmt.Sprintf("slot-%d", index))
	_ = os.Remove(hostPath)
	var stat unix.Stat_t
	if err := unix.Stat(eventPath, &stat); err != nil {
		_ = ioctlNoArg(file.Fd(), uiDevDestroy)
		return fail(err)
	}
	if err := unix.Mknod(hostPath, unix.S_IFCHR|0660, int(stat.Rdev)); err != nil {
		_ = ioctlNoArg(file.Fd(), uiDevDestroy)
		return fail(err)
	}
	slot := &Slot{
		Index: index, EventPath: eventPath, HostPath: hostPath,
		ContainerPath: fmt.Sprintf("/dev/input/event%d", 240+index), DeviceID: deviceID(hostPath),
	}
	slot.write = func(event []byte) error { _, err := file.Write(event); return err }
	slot.close = func() error {
		_ = os.Remove(hostPath)
		destroyErr := ioctlNoArg(file.Fd(), uiDevDestroy)
		closeErr := file.Close()
		if destroyErr != nil {
			return destroyErr
		}
		return closeErr
	}
	return slot, nil
}

func inputEvents() map[string]struct{} {
	result := map[string]struct{}{}
	paths, _ := filepath.Glob("/sys/class/input/event*")
	for _, path := range paths {
		result[filepath.Base(path)] = struct{}{}
	}
	return result
}

func waitForEvent(name string, before map[string]struct{}, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		paths, _ := filepath.Glob("/sys/class/input/event*")
		for _, path := range paths {
			base := filepath.Base(path)
			if _, existed := before[base]; existed {
				continue
			}
			value, err := os.ReadFile(filepath.Join(path, "device", "name"))
			if err == nil && strings.TrimSpace(string(value)) == name {
				devicePath := filepath.Join("/dev/input", base)
				for time.Now().Before(deadline) {
					if _, err := os.Stat(devicePath); err == nil {
						return devicePath, nil
					}
					time.Sleep(25 * time.Millisecond)
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return "", fmt.Errorf("timed out waiting for %q", name)
}

func ioctlInt(fd, request uintptr, value int) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, request, uintptr(value))
	if errno != 0 {
		return errno
	}
	return nil
}

func ioctlPointer(fd, request uintptr, value unsafe.Pointer) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, request, uintptr(value))
	if errno != 0 {
		return errno
	}
	return nil
}

func ioctlNoArg(fd, request uintptr) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, request, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

func supportedKeyCodes() []uint16 {
	return []uint16{btnSouth, btnEast, btnC, btnNorth, btnWest, btnZ, btnTL, btnTR, btnTL2, btnTR2, btnSelect, btnStart, btnMode, btnThumbL, btnThumbR, btnDPadUp, btnDPadDown, btnDPadLeft, btnDPadRight}
}

func supportedAxisCodes() []uint16 {
	return []uint16{absX, absY, absRX, absRY, absZ, absRZ, absHat0X, absHat0Y}
}
