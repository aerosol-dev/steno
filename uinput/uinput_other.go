//go:build !linux

// Non-Linux: virtual keyboard unimplemented until the Linux path is proven.
// (Windows: SendInput; macOS: CGEvent typed keys with Accessibility
// permission - both behind this same openDevice/tap/close surface.)
package uinput

import (
	"errors"
	"time"
)

// ErrUnsupportedOS is returned by Open on platforms without an
// implementation yet.
var ErrUnsupportedOS = errors.New("uinput: virtual keyboard not implemented on this OS yet")

type otherDev struct{}

func openDevice() (keyDevice, error) { return nil, ErrUnsupportedOS }

func (d *otherDev) tap(name string, shift bool, gap time.Duration) error {
	return ErrUnsupportedOS
}

func (d *otherDev) chord(mods []string, key string) error {
	return ErrUnsupportedOS
}

func (d *otherDev) close() error { return nil }
