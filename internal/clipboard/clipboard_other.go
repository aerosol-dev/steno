//go:build !linux && !windows

// Package clipboard: delivery facade - other-OS stubs. Linux is
// first-class; Windows/macOS implementations land with their ports
// (each needs its own paste-injection mechanism).
package clipboard

// IsTerminalClass is a stub on non-Linux platforms.
func IsTerminalClass(class string) bool { return false }

// DeleteCliphistEntry is a stub on non-Linux platforms.
func DeleteCliphistEntry(text string) {}

// SendPasteChord is a stub on non-Linux platforms.
func SendPasteChord(terminal bool) error { return nil }

// Close is a stub on non-Linux platforms.
func Close() {}
