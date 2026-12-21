//go:build windows

package hotkey

import "testing"

func TestWindowsShortcut(t *testing.T) {
	mods, vk, err := windowsShortcut(Parsed{"SUPER", "SHIFT", "D"})
	if err != nil {
		t.Fatal(err)
	}
	if mods != modWin|modShift || vk != 'D' {
		t.Fatalf("mods=%#x vk=%#x", mods, vk)
	}
	if _, vk, err := windowsShortcut(Parsed{"CTRL", "ALT", "F12"}); err != nil || vk != vkF1+11 {
		t.Fatalf("F12 vk=%#x err=%v", vk, err)
	}
	if _, _, err := windowsShortcut(Parsed{"CTRL", "BOGUS"}); err == nil {
		t.Fatal("unsupported key succeeded")
	}
}
