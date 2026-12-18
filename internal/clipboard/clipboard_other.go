//go:build !linux

// Package clipboard: delivery facade - other-OS stubs. Linux is
// first-class; Windows/macOS implementations land with their ports
// (each needs its own paste-injection mechanism).
package clipboard

import "time"

// IsTerminalClass is a stub on non-Linux platforms.
func IsTerminalClass(class string) bool { return false }

// Save is a stub on non-Linux platforms.
func Save() string { return "" }

// Set is a stub on non-Linux platforms.
func Set(text string) error { return nil }

// Restore is a stub on non-Linux platforms.
func Restore(prev string) {}

// DeleteCliphistEntry is a stub on non-Linux platforms.
func DeleteCliphistEntry(text string) {}

// SendPasteChord is a stub on non-Linux platforms.
func SendPasteChord(terminal bool) error { return nil }

// ScheduleAfterlife is a stub on non-Linux platforms.
func ScheduleAfterlife(prev, transcript string) { _ = time.Second }
