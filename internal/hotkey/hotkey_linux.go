//go:build linux

// Hyprland bind installation: write/update the steno managed blocks in the
// user's binds file (hotkey + window rule) and autostart file (resident
// overlay).
//
// Managed-block pattern: marker comments delimit everything steno owns.
// Install replaces the block between markers (or appends it), so running
// install twice never duplicates binds and reconfiguring the hotkey is a
// re-run - the same idea as the config schema sync test: one source of
// truth, generated artifacts are disposable.
package hotkey

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	beginMarker = "-- [steno:begin] managed by `steno hotkey --install`"
	endMarker   = "-- [steno:end]"

	// dictationBarRule maps the resident bar above other windows without
	// taking keyboard focus. Hiding a focused bar makes Hyprland restore
	// focus, which showed up as a destination border flicker around paste.
	dictationBarRule = `hl.window_rule({ match = { class = "steno-live" }, float = true, pin = true, no_focus = true })`

	autoBeginMarker = "-- [steno:autostart:begin] managed by `steno hotkey --install`"
	autoEndMarker   = "-- [steno:autostart:end]"
)

// DefaultBindsFile is the live Hyprland user-binds file on this machine
// (DankMaterialShell layout). Note: conf/custom.lua is NOT in the require
// chain on this setup - dms/binds-user.lua is the file that actually loads.
func DefaultBindsFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "hypr", "dms", "binds-user.lua")
}

// DefaultAutostartFile is the verified autostart hook on this setup:
// conf/autostart.lua registers hl.on("hyprland.start") handlers, and
// hl.exec_cmd spawns detached (hypridle/nm-applet pattern). It IS in the
// require chain (hyprland.lua requires conf/autostart).
func DefaultAutostartFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "hypr", "conf", "autostart.lua")
}

// Install writes (or replaces) the steno managed Hyprland window rules in
// bindsPath (the hotkey itself is a runtime IPC bind owned by the app).
// The Flatpak is the only app launcher/autostart; host desktop entries,
// icons and autostart files from older installs are removed. Returns the
// binds block for display.
func xdgAutostartFile() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = filepath.Join(homeDir(), ".config")
	}
	return filepath.Join(base, "autostart", "steno-dashboard.desktop")
}

// removeHostLaunchers deletes host launcher entries, icon and host login
// autostart from older dev installs. The Flatpak app owns its own desktop
// entry/icon; host binaries are dev-only now.
func removeHostLaunchers(home string) {
	_ = os.Remove(filepath.Join(home, ".local", "share", "applications", "steno-live.desktop"))
	_ = os.Remove(filepath.Join(home, ".local", "share", "applications", "steno-dashboard.desktop"))
	_ = os.Remove(filepath.Join(home, ".local", "share", "applications", "steno-settings.desktop"))
	_ = os.Remove(filepath.Join(home, ".local", "share", "icons", "hicolor", "scalable", "apps", "steno.svg"))
	_ = os.Remove(xdgAutostartFile())
}

// Uninstall removes managed launcher entries, the login autostart entry
// and legacy managed blocks (bind/rule + old Hyprland autostart). Portal
// shortcut registrations are session-scoped: killing the resident drops
// them.
func Uninstall(bindsPath, autostartPath string) error {
	home, _ := os.UserHomeDir()
	removeHostLaunchers(home)
	for _, f := range []string{bindsPath, autostartPath} {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue // never installed - fine
		}
		_ = f
		updated := stripBlock(string(raw), beginMarker, endMarker)
		updated = stripBlock(updated, autoBeginMarker, autoEndMarker)
		if err := os.WriteFile(f, []byte(updated), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func stripBlock(content, beginMarker, endMarker string) string {
	bi := strings.Index(content, beginMarker)
	ei := strings.Index(content, endMarker)
	if bi >= 0 && ei >= 0 && ei > bi {
		return content[:bi] + content[ei+len(endMarker):]
	}
	return content
}

func Install(bindsPath, autostartPath, exe string, p Parsed) (string, error) {
	if exe == "" {
		return "", fmt.Errorf("hotkey: executable path is empty")
	}
	if _, err := os.Stat(exe); err != nil {
		return "", fmt.Errorf("hotkey: executable %s: %w", exe, err)
	}

	// The block owns session WIRING only: window rules live here. The
	// hotkey itself is bound at runtime over Hyprland IPC (hl.bind) by the
	// dashboard while the app is open, so it works with no host config
	// writes (including inside Flatpak). Replacing this block also strips
	// any legacy static steno bind from older installs.
	_ = p
	block := beginMarker + "\n" +
		// no_focus keeps the destination window focused while the resident
		// bar maps and hides, avoiding a focus-border flicker on dictation.
		// no size rule: Hyprland re-enforces size rules on every client
		// resize request - it would pin the bar and block expand/collapse.
		// Initial geometry comes from the app (460x54).
		dictationBarRule + "\n" +
		// No size rule: Hyprland re-enforces size rules on client resize
		// requests, which would pin the app and block maximize/fullscreen.
		"hl.window_rule({ match = { class = \"steno-dashboard\" }, float = true })\n" +
		"hl.window_rule({ match = { class = \"dev.aerosol.Steno\" }, float = true })\n" +
		"hl.window_rule({ match = { class = \"steno-meetbar\" }, float = true, pin = true })\n" +
		endMarker + "\n"

	// Keep the Flatpak as the single app entry: drop any host launcher,
	// icon and host autostart left by older dev installs.
	removeHostLaunchers(homeDir())

	raw, err := os.ReadFile(bindsPath)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	updated := replaceBlock(string(raw), block, beginMarker, endMarker)
	if err := os.MkdirAll(filepath.Dir(bindsPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(bindsPath, []byte(updated), 0o644); err != nil {
		return "", err
	}

	// Resident overlay autostart is GONE: the dashboard app owns the bar
	// lifecycle (it starts the bar warm and hidden when the app opens, and
	// stops it on close). Strip any legacy Hyprland autostart block from
	// older installs so the bar is not started standalone at login.
	rawAuto, err := os.ReadFile(autostartPath)
	if err == nil {
		cleaned := stripBlock(string(rawAuto), autoBeginMarker, autoEndMarker)
		if cleaned != string(rawAuto) {
			if err := os.WriteFile(autostartPath, []byte(cleaned), 0o644); err != nil {
				return "", err
			}
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}

	return block, nil
}

// replaceBlock swaps the managed block (markers included) or appends it.
func replaceBlock(content, block, beginMarker, endMarker string) string {
	bi := strings.Index(content, beginMarker)
	ei := strings.Index(content, endMarker)
	if bi >= 0 && ei >= 0 && ei > bi {
		return content[:bi] + block + content[ei+len(endMarker):]
	}
	if !strings.HasSuffix(content, "\n") && content != "" {
		content += "\n"
	}
	return content + "\n" + block
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}
