//go:build linux

package clipboard

import "testing"

func TestChordTransport(t *testing.T) {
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
