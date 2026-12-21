//go:build windows

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsDefaultPaths(t *testing.T) {
	cfg, err := DefaultConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(os.Getenv("APPDATA"), "steno"); cfg != want {
		t.Fatalf("config dir = %q, want %q", cfg, want)
	}
	data, err := DefaultDataDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(os.Getenv("LOCALAPPDATA"), "steno"); data != want {
		t.Fatalf("data dir = %q, want %q", data, want)
	}
}
