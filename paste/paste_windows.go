//go:build windows

// Windows paste hooks forward to the shared clipboard implementation.
package paste

import (
	"context"

	"steno/internal/clipboard"
)

func setClipboard(text string) error { return clipboard.SetClipboardText(text) }

func activeWindow() (class, addr string, err error) { return clipboard.FocusedWindow() }

func sendKeystroke(_ context.Context, mods, _ string) error {
	return clipboard.SendPasteChord(mods == "CTRL SHIFT")
}

// FocusedWindow reports the foreground window class and HWND.
func FocusedWindow() (class, addr string, err error) { return clipboard.FocusedWindow() }

// FocusWindow restores foreground focus to a saved HWND.
func FocusWindow(addr string) error { return clipboard.FocusWindow(addr) }
