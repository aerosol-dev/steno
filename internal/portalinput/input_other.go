//go:build !linux

package portalinput

import "errors"

// ErrUnavailable is returned on platforms without the XDG portal.
var ErrUnavailable = errors.New("portalinput: unavailable")

// ErrPermDenied is returned when portal permission is denied.
var ErrPermDenied = errors.New("portalinput: permission denied")

// SendPasteChord is a no-op stub off Linux.
func SendPasteChord(bool) error { return ErrUnavailable }

// Close is a no-op stub off Linux.
func Close() error { return nil }
