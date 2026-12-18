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
	"time"
)

const (
	beginMarker = "-- [steno:begin] managed by `steno hotkey --install`"
	endMarker   = "-- [steno:end]"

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

// Install writes (or replaces) the steno managed blocks: the bind + window
// rule in bindsPath, and the resident-overlay autostart in autostartPath.
// Returns the binds block for display.
// ReloadEnv returns the process env with HYPRLAND_INSTANCE_SIGNATURE
// pointing at the LIVE instance (newest dir under $XDG_RUNTIME_DIR/hypr,
// stale dirs from crashed sessions sort unpredictably, and a shell may
// carry an old export). Used for hyprctl calls from installer/uninstall.
func ReloadEnv() ([]string, error) {
	hyprDir := filepath.Join(homeDir(), "..", "..", "run", "user")
	// Prefer XDG_RUNTIME_DIR; home-derived path is only a fallback shape.
	if rd := os.Getenv("XDG_RUNTIME_DIR"); rd != "" {
		hyprDir = filepath.Join(rd, "hypr")
	} else if uid := os.Getuid(); uid > 0 {
		hyprDir = fmt.Sprintf("/run/user/%d/hypr", uid)
	}
	entries, err := os.ReadDir(hyprDir)
	if err != nil {
		return os.Environ(), nil // no dirs: let plain env try
	}
	best, bestMod := "", time.Time{}
	for _, e := range entries {
		fi, ferr := e.Info()
		if ferr != nil || !e.IsDir() {
			continue
		}
		if fi.ModTime().After(bestMod) {
			best, bestMod = e.Name(), fi.ModTime()
		}
	}
	if best == "" {
		return os.Environ(), nil
	}
	return append(os.Environ(),
		"HYPRLAND_INSTANCE_SIGNATURE="+best), nil
}

// xdgAutostartFile is the desktop-neutral Linux login autostart entry
// (XDG autostart spec). macOS (LaunchAgent) and Windows (Run key / Startup
// folder) get their own implementations when those ports land.
func xdgAutostartFile() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = filepath.Join(homeDir(), ".config")
	}
	return filepath.Join(base, "autostart", "steno-dashboard.desktop")
}

// Uninstall removes managed launcher entries, the login autostart entry
// and legacy managed blocks (bind/rule + old Hyprland autostart). Portal
// shortcut registrations are session-scoped: killing the resident drops
// them.
func Uninstall(bindsPath, autostartPath string) error {
	home, _ := os.UserHomeDir()
	desktopFile := filepath.Join(home, ".local", "share", "applications", "steno-live.desktop")
	_ = os.Remove(desktopFile)
	_ = os.Remove(filepath.Join(home, ".local", "share", "applications", "steno-dashboard.desktop"))
	_ = os.Remove(filepath.Join(home, ".local", "share", "applications", "steno-settings.desktop"))
	_ = os.Remove(filepath.Join(home, ".local", "share", "icons", "hicolor", "scalable", "apps", "steno.svg"))
	_ = os.Remove(xdgAutostartFile())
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

	liveBin := filepath.Join(filepath.Dir(exe), "steno-live")
	// The block owns session WIRING only: window rule + autostart hook
	// live here too. The hotkey itself is app-owned (GlobalShortcuts
	// portal, registered by steno-live at startup) - no bind line, and
	// replacing this block strips any legacy steno bind from older
	// installs (the whole managed block is rewritten).
	_ = liveBin
	block := beginMarker + "\n" +
		"hl.unbind(" + quote(p.String()) + ")\n" +
		BindLine(p, exe) + "\n" +
		// no size rule: Hyprland re-enforces size rules on every client
		// resize request - it would pin the bar and block expand/collapse.
		// Initial geometry comes from the app (440x54).
		"hl.window_rule({ match = { class = \"steno-live\" }, float = true, pin = true })\n" +
		"hl.window_rule({ match = { class = \"steno-dashboard\" }, float = true, size = { 960, 660 } })\n" +
		endMarker + "\n"

	var desktopPaths []string
	// Desktop entries. steno-live is a hidden background helper (NoDisplay)
	// that still serves the portal router, which resolves the caller's
	// app_id from a desktop entry matching the executable. The VISIBLE
	// launcher entry is the dashboard app ("steno") - the single home
	// window where dictation, settings, and later modules live.
	home := homeDir()
	desktopDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(desktopDir, 0o755); err != nil {
		return "", err
	}
	desktop := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=steno overlay\n" +
		"GenericName=Dictation bar\n" +
		"Comment=Resident dictation bar (started by the steno dashboard / hotkey)\n" +
		"Exec=" + liveBin + "\n" +
		"Icon=steno\n" +
		"Terminal=false\n" +
		"NoDisplay=true\n" +
		"Categories=AudioVideo;Audio;\n" +
		"StartupNotify=false\n"
	desktopPath := filepath.Join(desktopDir, "steno-live.desktop")
	if err := os.WriteFile(desktopPath, []byte(desktop), 0o644); err != nil {
		return "", err
	}
	desktopPaths = append(desktopPaths, desktopPath)
	// Drop the old separate settings launcher entry - settings is a
	// module inside the dashboard now.
	_ = os.Remove(filepath.Join(desktopDir, "steno-settings.desktop"))

	dashboardBin := filepath.Join(filepath.Dir(exe), "steno-dashboard")
	if _, serr := os.Stat(dashboardBin); serr == nil {
		ddesktop := "[Desktop Entry]\n" +
			"Type=Application\n" +
			"Name=steno\n" +
			"GenericName=Dictation\n" +
			"Comment=steno - dictation, settings, and modules\n" +
			"Exec=" + dashboardBin + "\n" +
			"Icon=steno\n" +
			"Terminal=false\n" +
			"Categories=AudioVideo;Audio;Utility;\n" +
			"Keywords=speech;voice;transcribe;microphone;steno;dictation;\n" +
			"StartupNotify=false\n"
		dpath := filepath.Join(desktopDir, "steno-dashboard.desktop")
		if err := os.WriteFile(dpath, []byte(ddesktop), 0o644); err != nil {
			return "", err
		}
		desktopPaths = append(desktopPaths, dpath)

		// Login autostart: the app opens at login and warms the resident
		// bar (model loaded, hidden), so the hotkey works right away. The
		// resident bar itself is never autostarted standalone. Linux uses
		// the XDG autostart spec; macOS/Windows get native autostart when
		// those facades land.
		autoFile := xdgAutostartFile()
		if err := os.MkdirAll(filepath.Dir(autoFile), 0o755); err != nil {
			return "", err
		}
		autoDesktop := "[Desktop Entry]\n" +
			"Type=Application\n" +
			"Name=steno\n" +
			"Comment=Local dictation app (opens the dashboard and warms the dictation bar)\n" +
			"Exec=" + dashboardBin + "\n" +
			"Icon=steno\n" +
			"Terminal=false\n" +
			"X-GNOME-Autostart-enabled=true\n"
		if err := os.WriteFile(autoFile, []byte(autoDesktop), 0o644); err != nil {
			return "", err
		}
		desktopPaths = append(desktopPaths, autoFile)
	}

	// App icon: dark pill + emerald waveform (same shape as the overlay).
	iconDir := filepath.Join(home, ".local", "share", "icons", "hicolor", "scalable", "apps")
	if err := os.MkdirAll(iconDir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(iconDir, "steno.svg"), []byte(stenoIconSVG), 0o644); err != nil {
		return "", err
	}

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

func quote(s string) string {
	return "\"" + strings.ReplaceAll(s, `"`, `\"`) + "\""
}

// stenoIconSVG: the launcher icon - dark glass pill with the emerald
// waveform, matching the overlay bar.
const stenoIconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
  <rect x="2" y="10" width="60" height="44" rx="11" fill="#0d0f13"/>
  <rect x="2" y="10" width="60" height="44" rx="11" fill="none" stroke="#2a3330" stroke-width="2"/>
  <g fill="#4edea3">
    <rect x="15" y="27" width="4" height="10" rx="2"/>
    <rect x="22" y="21" width="4" height="22" rx="2"/>
    <rect x="29" y="17" width="4" height="30" rx="2"/>
    <rect x="36" y="23" width="4" height="18" rx="2"/>
    <rect x="43" y="28" width="4" height="8" rx="2"/>
  </g>
</svg>
`
