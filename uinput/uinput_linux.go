//go:build linux

// Linux backend: /dev/uinput evdev virtual keyboard.
//
// Kernel ABI lessons earned in this file:
//   - ioctl request numbers are COMPUTED, not magic constants:
//     _IOW('U', 100, int) packs direction + size + magic + number
//   - input_event is 24 bytes on 64-bit (timeval 16 + type 2 + code 2 +
//     value 4); binary.Write on a Go struct would PACK fields and corrupt
//     the ABI (Value must sit at offset 20, not 18) - hence byte offsets
//   - every event batch ends with EV_SYN, or apps never see the keystroke
//   - the keymap must be registered BEFORE UI_DEV_CREATE - frozen after
package uinput

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// ioctl numbers from /usr/include/linux/uinput.h - READ THE SYSTEM HEADER,
// never trust memorized constants (UI_DEV_CREATE moved from 101 to 1 in the
// modern sysfs-era API; the old numbers give EINVAL, the exact bug we hit).
const (
	uiSetEvbit   = (1 << 30) | (4 << 16) | (0x55 << 8) | 100 // _IOW('U', 100, int)
	uiSetKeybit  = (1 << 30) | (4 << 16) | (0x55 << 8) | 101
	uiDevSetup   = (1 << 30) | (92 << 16) | (0x55 << 8) | 3 // _IOW('U', 3, struct uinput_setup) - 92-byte struct
	uiDevCreate  = (0x55 << 8) | 1                          // _IO('U', 1)
	uiDevDestroy = (0x55 << 8) | 2                          // _IO('U', 2)

	evSyn = 0x00
	evKey = 0x01

	keyLeftShift = 42
	keyLeftCtrl  = 29
)

// evdevCodes maps shared key names to Linux input-event codes
// (input-event-codes.h).
var evdevCodes = map[string]uint16{
	"a": 30, "b": 48, "c": 46, "d": 32, "e": 18, "f": 33, "g": 34,
	"h": 35, "i": 23, "j": 36, "k": 37, "l": 38, "m": 50, "n": 49,
	"o": 24, "p": 25, "q": 16, "r": 19, "s": 31, "t": 20, "u": 22,
	"v": 47, "w": 17, "x": 45, "y": 21, "z": 44,
	"1": 2, "2": 3, "3": 4, "4": 5, "5": 6, "6": 7, "7": 8, "8": 9,
	"9": 10, "0": 11,
	"space": 57, "enter": 28,
	"period": 52, "comma": 51, "slash": 53, "semicolon": 39,
	"apostrophe": 40, "bracketleft": 26, "bracketright": 27,
	"backslash": 43, "minus": 12, "equal": 13, "grave": 41,
}

type uinputDev struct {
	f *os.File
}

func openDevice() (keyDevice, error) {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("uinput: open /dev/uinput: %w (are you in the input group?)", err)
	}
	dev := &uinputDev{f: f}

	// Register event types and the full keymap BEFORE UI_DEV_CREATE,
	// the keymap is frozen at device creation.
	if err := dev.ioctlInt(uiSetEvbit, int(evKey)); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := dev.ioctlInt(uiSetEvbit, int(evSyn)); err != nil {
		_ = f.Close()
		return nil, err
	}
	for _, code := range evdevCodes {
		if err := dev.ioctlInt(uiSetKeybit, int(code)); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	// Modifier keys for chord() (paste transport fallback).
	for _, code := range []int{keyLeftCtrl, keyLeftShift} {
		if err := dev.ioctlInt(uiSetKeybit, code); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	if err := dev.ioctlInt(uiSetKeybit, int(keyLeftShift)); err != nil {
		_ = f.Close()
		return nil, err
	}

	// UI_DEV_SETUP: struct uinput_setup { input_id(8B); name[80]; ff_effects_max u32 }
	// - identity so the compositor sees a named device instead of an anonymous one.
	var setup [92]byte
	setup[0] = 0x06 // bustype = BUS_VIRTUAL
	setup[2] = 0x01 // vendor
	setup[4] = 0x01 // product
	setup[6] = 0x01 // version
	copy(setup[8:88], []byte("steno virtual keyboard"))
	if err := dev.ioctlBuf(uiDevSetup, setup[:]); err != nil {
		_ = f.Close()
		return nil, err
	}

	if err := dev.ioctl(uiDevCreate); err != nil {
		_ = f.Close()
		return nil, err
	}
	// The compositor needs a beat to register the new input device.
	time.Sleep(60 * time.Millisecond)
	return dev, nil
}

func (d *uinputDev) tap(name string, shift bool, gap time.Duration) error {
	code, ok := evdevCodes[name]
	if !ok {
		return fmt.Errorf("uinput: no evdev code for key %q", name)
	}
	if shift {
		if err := d.emit(evKey, keyLeftShift, 1); err != nil {
			return err
		}
	}
	if err := d.emit(evKey, code, 1); err != nil {
		return err
	}
	time.Sleep(gap)
	if err := d.emit(evKey, code, 0); err != nil {
		return err
	}
	if shift {
		if err := d.emit(evKey, keyLeftShift, 0); err != nil {
			return err
		}
	}
	return d.emit(evSyn, 0, 0)
}

// emit writes one 24-byte input_event. Field offsets are hand-placed:
// timeval(16 zeroed bytes) + type(2) + code(2) + value(4).
// chord presses+releases key with mods held (mods are evdev key NAMES
// from the keyDevice's own vocabulary, e.g. "leftctrl").
func (d *uinputDev) chord(mods []string, key string) error {
	codeOf := map[string]uint16{
		"leftctrl":  uint16(keyLeftCtrl),
		"leftshift": uint16(keyLeftShift),
		"v":         evdevCodes["v"],
	}
	hold := make([]uint16, 0, len(mods))
	for _, m := range mods {
		code, ok := codeOf[m]
		if !ok {
			return fmt.Errorf("uinput: unknown chord modifier %q", m)
		}
		hold = append(hold, code)
	}
	for _, code := range hold {
		if err := d.emit(evKey, code, 1); err != nil {
			return err
		}
	}
	if err := d.emit(evSyn, 0, 0); err != nil {
		return err
	}
	kc, ok := codeOf[key]
	if !ok {
		return fmt.Errorf("uinput: unknown chord key %q", key)
	}
	if err := d.emit(evKey, kc, 1); err != nil {
		return err
	}
	if err := d.emit(evSyn, 0, 0); err != nil {
		return err
	}
	if err := d.emit(evKey, kc, 0); err != nil {
		return err
	}
	// Release modifiers in reverse - never leave a stuck modifier.
	for i := len(hold) - 1; i >= 0; i-- {
		if err := d.emit(evKey, hold[i], 0); err != nil {
			return err
		}
	}
	return d.emit(evSyn, 0, 0)
}

func (d *uinputDev) emit(typ, code uint16, value int32) error {
	var b [24]byte
	b[16] = byte(typ)
	b[17] = byte(typ >> 8)
	b[18] = byte(code)
	b[19] = byte(code >> 8)
	b[20] = byte(value)
	b[21] = byte(value >> 8)
	b[22] = byte(value >> 16)
	b[23] = byte(value >> 24)
	_, err := d.f.Write(b[:])
	return err
}

func (d *uinputDev) ioctlInt(req uintptr, value int) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, d.f.Fd(), req, uintptr(value))
	if errno != 0 {
		return fmt.Errorf("uinput: ioctl: %w", errno)
	}
	return nil
}

func (d *uinputDev) ioctlBuf(req uintptr, buf []byte) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, d.f.Fd(), req, uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return fmt.Errorf("uinput: ioctl: %w", errno)
	}
	return nil
}

func (d *uinputDev) ioctl(req uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, d.f.Fd(), req, 0)
	if errno != 0 {
		return fmt.Errorf("uinput: ioctl: %w", errno)
	}
	return nil
}

func (d *uinputDev) close() error {
	if d.f == nil {
		return nil
	}
	_ = d.ioctl(uiDevDestroy)
	return d.f.Close()
}
