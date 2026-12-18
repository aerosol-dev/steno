//go:build linux

package clipboard

import "testing"

func TestChordTransport(t *testing.T) {
	t.Setenv("FLATPAK_ID", "")
	cases := map[string]string{
		"":            "auto",
		"auto":        "auto",
		"uinput":      "uinput",
		"UINPUT":      "uinput",
		"compositor":  "compositor",
		"compositor ": "compositor",
		"bogus":       "auto",
	}
	for in, want := range cases {
		t.Setenv("STENO_CHORD", in)
		if got := chordTransport(); got != want {
			t.Errorf("STENO_CHORD=%q -> %q, want %q", in, got, want)
		}
	}
}

func TestChordTransportFlatpakDefault(t *testing.T) {
	t.Setenv("FLATPAK_ID", "org.autoschool.Steno")
	t.Setenv("STENO_CHORD", "")
	if got := chordTransport(); got != "compositor" {
		t.Fatalf("flatpak default transport = %q, want compositor", got)
	}
	t.Setenv("STENO_CHORD", "uinput")
	if got := chordTransport(); got != "uinput" {
		t.Fatalf("explicit STENO_CHORD wins = %q", got)
	}
}
