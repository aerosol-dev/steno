package platform

import "testing"

func TestSiblingBinaryName(t *testing.T) {
	if got := siblingBinaryName("steno-live", "linux"); got != "steno-live" {
		t.Fatalf("linux = %q", got)
	}
	if got := siblingBinaryName("steno-live", "windows"); got != "steno-live.exe" {
		t.Fatalf("windows = %q", got)
	}
	if got := siblingBinaryName("steno-live.exe", "windows"); got != "steno-live.exe" {
		t.Fatalf("windows existing suffix = %q", got)
	}
}
