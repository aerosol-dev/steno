package hotkey

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in      string
		want    Parsed
		wantErr bool
	}{
		{"SUPER + SHIFT + D", Parsed{"SUPER", "SHIFT", "D"}, false},
		{"super+shift+d", Parsed{"SUPER", "SHIFT", "D"}, false}, // normalization
		{"ctrl + alt + return", Parsed{"CTRL", "ALT", "RETURN"}, false},
		{"D", nil, true},                 // key without modifier
		{"SUPER +", nil, true},           // empty key
		{"SUPER + MOUSE + D", nil, true}, // MOUSE is not a modifier we accept
		{"", nil, true},                  // empty
		{"SUPER + SHIFT + 9", Parsed{"SUPER", "SHIFT", "9"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, err := Parse(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Parse(%q) = %v, want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tc.in, err)
			}
			if got.String() != tc.want.String() {
				t.Errorf("normalized = %q, want %q", got.String(), tc.want.String())
			}
		})
	}
}

func TestBindLine(t *testing.T) {
	p, err := Parse("SUPER + SHIFT + D")
	if err != nil {
		t.Fatal(err)
	}
	line := BindLine(p, "/mnt/dev/Repos/steno/bin/steno")
	want := `hl.bind("SUPER + SHIFT + D", hl.dsp.exec_cmd("/mnt/dev/Repos/steno/bin/steno record"), { description = "steno dictation" })`
	if line != want {
		t.Errorf("BindLine =\n%s\nwant\n%s", line, want)
	}
}

func TestDictationBarRuleSuppressesFocus(t *testing.T) {
	if !strings.Contains(dictationBarRule, `match = { class = "steno-live" }`) {
		t.Fatalf("rule does not match steno-live: %s", dictationBarRule)
	}
	for _, want := range []string{"float = true", "pin = true", "no_focus = true"} {
		if !strings.Contains(dictationBarRule, want) {
			t.Fatalf("rule missing %q: %s", want, dictationBarRule)
		}
	}
}
