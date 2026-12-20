//go:build linux

package hotkey

import (
	"strings"
	"testing"

	"steno/hyprland"
)

func TestBindMatches(t *testing.T) {
	p, err := Parse("SUPER + SHIFT + D")
	if err != nil {
		t.Fatal(err)
	}
	if !bindMatches(hyprland.Binding{Key: "D", ModMask: maskSuper | maskShift}, p) {
		t.Fatal("expected SUPER+SHIFT+D to match")
	}
	if bindMatches(hyprland.Binding{Key: "D", ModMask: maskSuper}, p) {
		t.Fatal("modmask mismatch should not match")
	}
	if bindMatches(hyprland.Binding{Key: "Z", ModMask: maskSuper | maskShift}, p) {
		t.Fatal("key mismatch should not match")
	}
}

func TestBindCombo(t *testing.T) {
	cases := []struct {
		b    hyprland.Binding
		want string
	}{
		{hyprland.Binding{Key: "d", ModMask: maskSuper | maskShift}, "SUPER + SHIFT + D"},
		{hyprland.Binding{Key: "Return", ModMask: maskCtrl | maskAlt}, "CTRL + ALT + RETURN"},
		{hyprland.Binding{Key: "F12", ModMask: 0}, "F12"},
	}
	for _, tc := range cases {
		if got := bindCombo(tc.b); got != tc.want {
			t.Errorf("bindCombo(%+v) = %q, want %q", tc.b, got, tc.want)
		}
	}
}

func TestDictationBarRuntimeLua(t *testing.T) {
	lua := dictationBarRuntimeLua()
	for _, want := range []string{`_G.__steno_live_rule:set_enabled(false)`,
		`name = "steno-live-runtime"`, `no_focus = true`} {
		if !strings.Contains(lua, want) {
			t.Fatalf("runtime Lua missing %q: %s", want, lua)
		}
	}
}
