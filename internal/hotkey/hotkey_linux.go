//go:build linux

// Hyprland bind installation: write/update the steno managed blocks in the
// user's binds file (hotkey + window rule) and autostart file (resident
// overlay).
//
// Managed-block pattern: marker comments delimit everything steno owns.
// Install replaces the block between markers (or appends it), so running
// install twice never duplicates binds and reconfiguring the hotkey is a
// re-run — the same idea as the config schema sync test: one source of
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

	autoBeginMarker = "-- [steno:autostart:begin] managed by `steno hotkey --install`"
	autoEndMarker   = "-- [steno:autostart:end]"
)

// DefaultBindsFile is the live Hyprland user-binds file on this machine
// (DankMaterialShell layout). Note: conf/custom.lua is NOT in the require
// chain on this setup — dms/binds-user.lua is the file that actually loads.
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
func Install(bindsPath, autostartPath, exe string, p Parsed) (string, error) {
	if exe == "" {
		return "", fmt.Errorf("hotkey: executable path is empty")
	}
	if _, err := os.Stat(exe); err != nil {
		return "", fmt.Errorf("hotkey: executable %s: %w", exe, err)
	}

	liveBin := filepath.Join(filepath.Dir(exe), "steno-live")
	block := beginMarker + "\n" +
		"hl.unbind(" + quote(p.String()) + ")\n" +
		BindLine(p, exe) + "\n" +
		"hl.window_rule({ match = { class = \"steno-live\" }, float = true, pin = true, size = { 440, 54 } })\n" +
		endMarker + "\n"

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

	// Resident overlay autostart: hidden + warm from session start, so the
	// FIRST hotkey press is instant. The overlay refuses to double-start
	// (socket ownership), so re-running this on Hyprland reload is safe.
	autoBlock := autoBeginMarker + "\n" +
		"hl.on(\"hyprland.start\", function()\n" +
		"    hl.exec_cmd(" + quote("setsid "+liveBin+" >/dev/null 2>&1") + ")\n" +
		"end)\n" +
		autoEndMarker + "\n"

	rawAuto, err := os.ReadFile(autostartPath)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	updatedAuto := replaceBlock(string(rawAuto), autoBlock, autoBeginMarker, autoEndMarker)
	if err := os.MkdirAll(filepath.Dir(autostartPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(autostartPath, []byte(updatedAuto), 0o644); err != nil {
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

func quote(s string) string {
	return "\"" + strings.ReplaceAll(s, `"`, `\"`) + "\""
}
