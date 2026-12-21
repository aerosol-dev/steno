//go:build !linux

// Hotkey installation is compositor-specific; non-Linux defers.
package hotkey

import "errors"

// ErrUnsupportedOS is returned when hotkey installation is unavailable on
// this OS.
var ErrUnsupportedOS = errors.New("hotkey: install not supported on this OS")

// DefaultBindsFile is empty off Linux.
func DefaultBindsFile() string { return "" }

// DefaultAutostartFile is empty off Linux.
func DefaultAutostartFile() string { return "" }

// Install is unimplemented off Linux.
func Install(bindsPath, autostartPath, exe string, p Parsed) (string, error) {
	return "", ErrUnsupportedOS
}

// Uninstall is unimplemented off Linux.
func Uninstall(bindsPath, autostartPath string) error {
	return ErrUnsupportedOS
}
