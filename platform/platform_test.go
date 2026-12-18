package platform

import "testing"

func TestHotkeyDisplay(t *testing.T) {
	if got := HotkeyDisplay("SUPER + SHIFT + D"); got == "" {
		t.Fatal("empty display")
	}
	if got := HotkeyDisplay("CTRL + ALT + V"); got != "CTRL + ALT + V" {
		t.Fatalf("unexpected remap: %q", got)
	}
}

func TestDetectNotEmpty(t *testing.T) {
	info := Detect()
	if info.OS == "" || info.Session == "" || info.Desktop == "" {
		t.Fatalf("incomplete info: %+v", info)
	}
}
