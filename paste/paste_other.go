//go:build !linux && !windows

// Non-Linux paste hooks. Linux implements the Linux-specific helpers in
// paste_linux.go. Windows and macOS implementations land with their ports.
package paste

import "context"

func setClipboard(string) error { return ErrUnsupportedOS }

func activeWindow() (string, string, error) { return "", "", ErrUnsupportedOS }

func sendKeystroke(context.Context, string, string) error { return ErrUnsupportedOS }

// FocusedWindow reports the focused window for the live overlay.
func FocusedWindow() (class, addr string, err error) { return activeWindow() }

// FocusWindow restores focus to a destination window.
func FocusWindow(string) error { return ErrUnsupportedOS }
