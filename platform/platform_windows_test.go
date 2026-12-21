//go:build windows

package platform

import "testing"

func TestWindowsPlatformInfo(t *testing.T) {
	info := Detect()
	if info.OS != "windows" || info.Session != "win32" || info.Desktop != "Windows" {
		t.Fatalf("info = %+v", info)
	}
	if !info.CanAutoHotkey || info.HotkeyBackend != "win32" {
		t.Fatalf("hotkey info = %+v", info)
	}
	if got := HotkeyDisplay("SUPER + SHIFT + D"); got != "WIN + SHIFT + D" {
		t.Fatalf("hotkey display = %q", got)
	}
}
