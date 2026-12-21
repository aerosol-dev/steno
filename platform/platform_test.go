//go:build linux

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

func TestDetectBackends(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		backend string
		auto    bool
	}{
		{
			name:    "hyprland",
			env:     map[string]string{"XDG_CURRENT_DESKTOP": "Hyprland", "WAYLAND_DISPLAY": "wayland-1", "HYPRLAND_INSTANCE_SIGNATURE": "sig"},
			backend: "Hyprland IPC",
			auto:    true,
		},
		{
			name:    "gnome wayland portal",
			env:     map[string]string{"XDG_CURRENT_DESKTOP": "GNOME", "WAYLAND_DISPLAY": "wayland-1"},
			backend: "Global Shortcuts portal",
			auto:    true,
		},
		{
			name:    "kde x11 key grab",
			env:     map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "DISPLAY": ":0"},
			backend: "X11 key grab",
			auto:    true,
		},
		{
			name:    "flatpak manual hint uses flatpak command",
			env:     map[string]string{"FLATPAK_ID": "dev.aerosol.Steno"},
			backend: "",
			auto:    false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			get := func(key string) string { return tc.env[key] }
			got := detectWith(get)
			if got.CanAutoHotkey != tc.auto || got.HotkeyBackend != tc.backend {
				t.Fatalf("auto=%v backend=%q, want auto=%v backend=%q", got.CanAutoHotkey, got.HotkeyBackend, tc.auto, tc.backend)
			}
		})
	}
	got := detectWith(func(k string) string { return map[string]string{"FLATPAK_ID": "dev.aerosol.Steno"}[k] })
	if !contains(got.HotkeyNote, "flatpak run --command=steno dev.aerosol.Steno record") {
		t.Fatalf("flatpak note = %q", got.HotkeyNote)
	}
}
