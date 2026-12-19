//go:build linux

package dashboardinstance

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClaimIsSingleInstance(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	first, existing, err := Claim()
	if err != nil {
		t.Fatal(err)
	}
	if existing {
		t.Fatal("first claim reported existing")
	}
	defer first.Close()

	second, existing, err := Claim()
	if err != nil {
		t.Fatal(err)
	}
	if !existing || second != nil {
		t.Fatalf("second claim = (%v, existing=%v), want existing", second, existing)
	}
	select {
	case <-first.Shows():
	case <-time.After(2 * time.Second):
		t.Fatal("primary did not receive show")
	}

	// Closing the primary removes the socket so a later launch becomes
	// primary.
	first.Close()
	third, existing, err := Claim()
	if err != nil {
		t.Fatal(err)
	}
	if existing {
		t.Fatal("claim after close still reported existing")
	}
	third.Close()
}

func TestClaimReclaimsStaleSocket(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path := SocketPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, existing, err := Claim()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if existing {
		t.Fatal("stale socket treated as a live instance")
	}
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatalf("new primary socket not listening: %v", err)
	}
	_ = conn.Close()
}
