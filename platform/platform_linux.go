//go:build linux

package platform

import (
	"os"
	"strings"
)

func detect() Info {
	return detectWith(os.Getenv)
}

// detectWith is detect() with an injectable environment lookup, so backend
// selection tests do not depend on the host session.
func detectWith(getenv func(string) string) Info {
	i := Info{OS: "linux", Session: "unknown", Desktop: "unknown"}
	switch {
	case getenv("WAYLAND_DISPLAY") != "":
		i.Session = "wayland"
	case getenv("DISPLAY") != "":
		i.Session = "x11"
	}
	i.Desktop = normalizeDesktop(getenv("XDG_CURRENT_DESKTOP"))
	if i.Desktop == "unknown" && getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		i.Desktop = "Hyprland"
	}
	if id := getenv("FLATPAK_ID"); id != "" {
		i.Flatpak = true
		i.FlatpakID = id
	}
	recordCmd := "steno record"
	if i.Flatpak {
		id := i.FlatpakID
		if id == "" {
			id = DefaultFlatpakAppID
		}
		recordCmd = "flatpak run --command=steno " + id + " record"
	}

	if i.Desktop == "Hyprland" {
		// The app binds the hotkey over Hyprland IPC while open, which
		// works both on the host and inside Flatpak (no config writes).
		i.CanAutoHotkey = true
		i.HotkeyBackend = "Hyprland IPC"
		return i
	}
	switch i.Session {
	case "x11":
		i.CanAutoHotkey = true
		i.HotkeyBackend = "X11 key grab"
	case "wayland":
		i.CanAutoHotkey = true
		i.HotkeyBackend = "Global Shortcuts portal"
		i.HotkeyNote = "The desktop may ask for permission on first use. If unavailable, add a custom shortcut running: " + recordCmd
	default:
		i.HotkeyNote = hotkeyNote(i.Desktop, recordCmd)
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

func hotkeyNote(desktop, cmd string) string {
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
