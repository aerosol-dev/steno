//go:build linux

package x11

import "testing"

func TestKeysymForToken(t *testing.T) {
	cases := map[string]uint32{
		"D":         0x64,
		"d":         0x64,
		"9":         0x39,
		"RETURN":    0xff0d,
		"Return":    0xff0d,
		"space":     0x20,
		"F1":        0xffbe,
		"F12":       0xffc9,
		"LEFT":      0xff51,
		"Page_Down": 0xff56,
	}
	for in, want := range cases {
		got, err := keysymForToken(in)
		if err != nil {
			t.Fatalf("keysymForToken(%q): %v", in, err)
		}
		if uint32(got) != want {
			t.Errorf("keysymForToken(%q) = 0x%x, want 0x%x", in, got, want)
		}
	}
	if _, err := keysymForToken("bogus"); err == nil {
		t.Fatal("expected error for unknown key")
	}
}

func TestModMask(t *testing.T) {
	mask, err := modMask([]string{"SUPER", "SHIFT"})
	if err != nil {
		t.Fatal(err)
	}
	if mask != 64|1 {
		t.Fatalf("mask = %d, want %d", mask, 64|1)
	}
	if _, err := modMask([]string{"MOUSE"}); err == nil {
		t.Fatal("expected unsupported modifier error")
	}
}

func TestParseWMClass(t *testing.T) {
	if got := parseWMClass([]byte("foot\x00foot\x00")); got != "foot" {
		t.Fatalf("parseWMClass = %q", got)
	}
	if got := parseWMClass([]byte("gnome-terminal-server\x00Gnome-terminal\x00")); got != "Gnome-terminal" {
		t.Fatalf("parseWMClass = %q", got)
	}
}
