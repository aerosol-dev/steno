//go:build windows

package livecontrol

import (
	"os"
	"testing"
)

// TestLiveSocketAFUnix verifies that the shared newline JSON control socket
// works with Go's AF_UNIX support on Windows 10/11.
func TestLiveSocketAFUnix(t *testing.T) {
	dir, err := os.MkdirTemp("", "st")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	var got Cmd
	stop, ok := ListenLive(func(c Cmd) map[string]any {
		got = c
		return nil
	})
	if !ok {
		t.Fatal("ListenLive failed on Windows AF_UNIX")
	}
	defer stop()
	if err := SendToggle(); err != nil {
		t.Fatalf("SendToggle: %v", err)
	}
	if got.Cmd != "toggle" {
		t.Fatalf("got command %q, want toggle", got.Cmd)
	}
}
