//go:build linux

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

func TestDictationBarRuleAllowsClicksWithoutFocusStealing(t *testing.T) {
	if !strings.Contains(dictationBarRule, `match = { class = "steno-live" }`) {
		t.Fatalf("rule does not match steno-live: %s", dictationBarRule)
	}
	for _, want := range []string{
		"float = true",
		"pin = true",
		"no_initial_focus = true",
		"no_follow_mouse = true",
		"focus_on_activate = false",
		`suppress_event = "activate activatefocus"`,
	} {
		if !strings.Contains(dictationBarRule, want) {
			t.Fatalf("rule missing %q: %s", want, dictationBarRule)
		}
	}
	// Hyprland's no_focus rule also excludes the window from hit testing,
	// which makes every click fall through to the app behind the bar.
	if strings.Contains(dictationBarRule, "no_focus") {
		t.Fatalf("rule must not use no_focus (click-through on Hyprland): %s", dictationBarRule)
	}
}

func TestManagedRuleBlockOnlyOverlays(t *testing.T) {
	block := managedRuleBlock()
	for _, want := range []string{
		`class = "steno-live"`, `float = true, pin = true, no_initial_focus = true`,
		`class = "steno-meetbar"`, `float = true, pin = true`,
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("managed block missing %q: %s", want, block)
		}
	}
	for _, unwanted := range []string{"steno-dashboard", "dev.aerosol.Steno"} {
		if strings.Contains(block, unwanted) {
			t.Fatalf("managed block must not rule dashboard %q: %s", unwanted, block)
		}
	}
}

func TestReplaceBlockDropsLegacyDashboardFloatRules(t *testing.T) {
	legacy := "before\n" + beginMarker + "\n" +
		dictationBarRule + "\n" +
		`hl.window_rule({ match = { class = "steno-dashboard" }, float = true })` + "\n" +
		`hl.window_rule({ match = { class = "dev.aerosol.Steno" }, float = true })` + "\n" +
		meetbarRule + "\n" + endMarker + "\nafter\n"
	updated := replaceBlock(legacy, managedRuleBlock(), beginMarker, endMarker)
	if !strings.Contains(updated, "before\n") || !strings.Contains(updated, "\nafter\n") {
		t.Fatalf("surrounding content changed: %q", updated)
	}
	if strings.Contains(updated, "steno-dashboard") || strings.Contains(updated, "dev.aerosol.Steno") {
		t.Fatalf("legacy dashboard rules remain: %q", updated)
	}
	if !strings.Contains(updated, "steno-live") || !strings.Contains(updated, "steno-meetbar") {
		t.Fatalf("overlay rules missing: %q", updated)
	}
}
