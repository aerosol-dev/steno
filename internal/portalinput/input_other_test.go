//go:build !linux

package portalinput

import "testing"

func TestUnavailableStub(t *testing.T) {
	if err := SendPasteChord(false); err == nil {
		t.Fatal("expected unavailable error")
	}
	if err := Close(); err != nil {
		t.Fatal(err)
	}
}
