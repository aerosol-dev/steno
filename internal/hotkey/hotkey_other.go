//go:build !linux

// Hotkey installation is compositor-specific; non-Linux defers.
package hotkey

import "errors"

// Install is unimplemented off-Linux.
func Install(bindsPath, exe string, p Parsed) (string, error) {
	return "", ErrUnsupportedOS
}
