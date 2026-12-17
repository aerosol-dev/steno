package paste

import "testing"

func TestModsFor(t *testing.T) {
	tests := []struct {
		class string
		want  string
	}{
		{"foot", "CTRL SHIFT"},
		{"Ghostty", "CTRL SHIFT"},          // case-insensitive
		{"com.mitchellh.ghostty", "CTRL SHIFT"},
		{"org.wezfurlong.wezterm", "CTRL SHIFT"},
		{"firefox", "CTRL"},
		{"org.telegram.desktop", "CTRL"},
		{"", "CTRL"},
	}
	for _, tc := range tests {
		if got := modsFor(tc.class); got != tc.want {
			t.Errorf("modsFor(%q) = %q, want %q", tc.class, got, tc.want)
		}
	}
}
