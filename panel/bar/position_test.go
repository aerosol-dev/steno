package bar

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadAndResetPosition(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	path := PositionFile()
	if path == "" {
		t.Fatal("PositionFile returned empty path")
	}
	if want := filepath.Join(dir, "steno", barPositionFile); path != want {
		t.Fatalf("PositionFile = %q, want %q", path, want)
	}
	if _, ok := LoadPosition(); ok {
		t.Fatal("LoadPosition returned ok before save")
	}
	want := Position{X: 1234, Y: -56}
	if err := SavePosition(want); err != nil {
		t.Fatalf("SavePosition: %v", err)
	}
	got, ok := LoadPosition()
	if !ok || got != want {
		t.Fatalf("LoadPosition = %+v, %v, want %+v, true", got, ok, want)
	}
	if err := ResetPositionFile(); err != nil {
		t.Fatalf("ResetPositionFile: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("position file still exists: %v", err)
	}
	if _, ok := LoadPosition(); ok {
		t.Fatal("LoadPosition returned ok after reset")
	}
	// Missing file is not an error.
	if err := ResetPositionFile(); err != nil {
		t.Fatalf("ResetPositionFile missing: %v", err)
	}
}

func TestLoadPositionRejectsMalformedCoordinates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	path := PositionFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		"x=nope\ny=10\n",
		"x=10\n",
		"x=10\ny=nope\n",
		"[bar]\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if pos, ok := LoadPosition(); ok {
			t.Fatalf("LoadPosition(%q) = %+v, true, want false", body, pos)
		}
	}
}
