package hotkey

import "testing"

func TestParseDisplayModifierAliases(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"WIN + SHIFT + D", "SUPER + SHIFT + D"},
		{"win+shift+d", "SUPER + SHIFT + D"},
		{"CMD + ALT + SPACE", "SUPER + ALT + SPACE"},
		{"WINDOWS + CTRL + G", "SUPER + CTRL + G"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.in, err)
		}
		if got.String() != tc.want {
			t.Fatalf("Parse(%q) = %q, want %q", tc.in, got.String(), tc.want)
		}
	}
	if _, err := Parse("WIN + MOUSE + D"); err == nil {
		t.Fatal("unknown modifier accepted")
	}
}
