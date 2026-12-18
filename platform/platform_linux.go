//go:build linux

package platform

import (
	"os"
	"strings"
)

func detect() Info {
	i := Info{OS: "linux", Session: "unknown", Desktop: "unknown"}
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "":
		i.Session = "wayland"
	case os.Getenv("DISPLAY") != "":
		i.Session = "x11"
	}
	i.Desktop = normalizeDesktop(os.Getenv("XDG_CURRENT_DESKTOP"))
	if i.Desktop == "unknown" && os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		i.Desktop = "Hyprland"
	}
	if id := os.Getenv("FLATPAK_ID"); id != "" {
		i.Flatpak = true
		i.FlatpakID = id
	}
	if i.Desktop == "Hyprland" {
		// The app binds the hotkey over Hyprland IPC while open, which
		// works both on the host and inside Flatpak (no config writes).
		i.CanAutoHotkey = true
		return i
	}
	if i.Flatpak {
		i.HotkeyNote = "Automatic hotkey setup is Hyprland-only right now."
	} else {
		i.HotkeyNote = hotkeyNote(i.Desktop)
	}
	return i
}

// normalizeDesktop picks a known desktop name out of XDG_CURRENT_DESKTOP,
// which is a colon-separated list (e.g. "ubuntu:GNOME", "X-Cinnamon").
func normalizeDesktop(raw string) string {
	for _, part := range strings.Split(raw, ":") {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "hyprland":
			return "Hyprland"
		case "x-cinnamon", "cinnamon":
			return "Cinnamon"
		case "gnome":
			return "GNOME"
		case "kde":
			return "KDE"
		case "xfce":
			return "XFCE"
		case "sway":
			return "sway"
		case "cosmic":
			return "COSMIC"
		}
	}
	return "unknown"
}

func hotkeyNote(desktop string) string {
	const cmd = "steno record"
	switch desktop {
	case "Cinnamon":
		return "Cinnamon: System Settings > Keyboard > Shortcuts > Custom Shortcuts, add command: " + cmd + " (steno app must be running)."
	case "GNOME":
		return "GNOME: Settings > Keyboard > Custom Shortcuts, add command: " + cmd + " (steno app must be running)."
	case "KDE":
		return "KDE: System Settings > Keyboard > Shortcuts > Add > Command, command: " + cmd + " (steno app must be running)."
	case "XFCE":
		return "XFCE: Settings > Keyboard > Application Shortcuts, add command: " + cmd + " (steno app must be running)."
	default:
		return "Add a custom shortcut in your desktop settings that runs: " + cmd + " (steno app must be running)."
	}
}
