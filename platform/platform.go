// Package platform reports the runtime environment (OS, session type,
// desktop) so the UI can show the right hotkey names and setup steps.
//
// Detection is split behind build tags: platform_linux.go reads the
// desktop/session env vars present on Linux, platform_other.go covers
// macOS and Windows. Shared here: the Info shape and the key-name mapping.
package platform

import (
	"fmt"
	"runtime"
)

// Info is the detected environment exposed to the dashboard.
type Info struct {
	OS            string `json:"os"`                      // linux, macos, windows
	Session       string `json:"session"`                 // wayland, x11, quartz, win32, unknown
	Desktop       string `json:"desktop"`                 // Hyprland, Cinnamon, GNOME, KDE, XFCE, ...
	CanAutoHotkey bool   `json:"canAutoHotkey"`           // steno can bind the shortcut itself
	HotkeyBackend string `json:"hotkeyBackend,omitempty"` // selected automatic hotkey backend
	HotkeyNote    string `json:"hotkeyNote,omitempty"`    // setup or permission hint
	Flatpak       bool   `json:"flatpak"`                 // running inside a Flatpak sandbox
	FlatpakID     string `json:"flatpakID,omitempty"`     // FLATPAK_ID when set
}

// DefaultFlatpakAppID is the app id used in copy-paste instructions when
// FLATPAK_ID is not set.
const DefaultFlatpakAppID = "dev.aerosol.Steno"

// FlatpakBindLines returns the Hyprland bind and autostart lines for a
// Flatpak install. The app binds the hotkey at runtime over Hyprland IPC,
// so the bind line is only a manual fallback; the autostart line is shown
// in Settings as an optional copy-paste for starting steno at login.
func FlatpakBindLines(hotkey, appID string) (bind, autostart string) {
	if appID == "" {
		appID = DefaultFlatpakAppID
	}
	cmd := "flatpak run --command=steno " + appID + " record"
	bind = fmt.Sprintf("hl.bind(%q, hl.dsp.exec_cmd(%q), { description = \"steno dictation\" })", hotkey, cmd)
	autostart = fmt.Sprintf("hl.on(\"hyprland.start\", function()\n    hl.exec_cmd(%q)\nend)", "flatpak run "+appID)
	return bind, autostart
}

// Detect reports the current environment.
func Detect() Info { return detect() }

// HotkeyDisplay maps the stored modifier names to the current OS key
// names: SUPER stays SUPER on Linux, becomes WIN on Windows and CMD on macOS.
func HotkeyDisplay(hotkey string) string {
	repl := ""
	switch runtime.GOOS {
	case "darwin":
		repl = "CMD"
	case "windows":
		repl = "WIN"
	default:
		return hotkey
	}
	out := ""
	rest := hotkey
	for {
		i := indexSuper(rest)
		if i < 0 {
			out += rest
			break
		}
		out += rest[:i] + repl
		rest = rest[i+len("SUPER"):]
	}
	return out
}

func indexSuper(s string) int {
	for i := 0; i+len("SUPER") <= len(s); i++ {
		if s[i:i+len("SUPER")] == "SUPER" {
			return i
		}
	}
	return -1
}
