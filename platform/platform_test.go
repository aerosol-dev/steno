package platform

import "testing"

func TestHotkeyDisplay(t *testing.T) {
	if got := HotkeyDisplay("SUPER + SHIFT + D"); got == "" {
		t.Fatal("empty display")
	}
	if got := HotkeyDisplay("CTRL + ALT + V"); got != "CTRL + ALT + V" {
		t.Fatalf("unexpected remap: %q", got)
	}
}

func TestDetectNotEmpty(t *testing.T) {
	info := Detect()
	if info.OS == "" || info.Session == "" || info.Desktop == "" {
		t.Fatalf("incomplete info: %+v", info)
	}
}

func TestFlatpakBindLines(t *testing.T) {
	bind, auto := FlatpakBindLines("SUPER + SHIFT + D", "dev.aerosol.Steno")
	if bind == "" || auto == "" {
		t.Fatal("empty lines")
	}
	for _, want := range []string{"hl.bind", "flatpak run --command=steno dev.aerosol.Steno record", "hl.on", "flatpak run dev.aerosol.Steno"} {
		if !contains(bind, want) && !contains(auto, want) {
			t.Fatalf("missing %q in %q / %q", want, bind, auto)
		}
	}
}

func TestFlatpakBindLinesDefaultID(t *testing.T) {
	bind, auto := FlatpakBindLines("SUPER + SHIFT + D", "")
	for _, want := range []string{"dev.aerosol.Steno record", "flatpak run dev.aerosol.Steno"} {
		if !contains(bind, want) && !contains(auto, want) {
			t.Fatalf("missing default app id %q in %q / %q", want, bind, auto)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
