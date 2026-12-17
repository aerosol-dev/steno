//go:build linux

// Hyprland bind installation: write/update the steno managed block in the
// user's binds file.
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
)

// DefaultBindsFile is the live Hyprland user-binds file on this machine
// (DankMaterialShell layout). Note: conf/custom.lua is NOT in the require
// chain on this setup — dms/binds-user.lua is the file that actually loads.
func DefaultBindsFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "hypr", "dms", "binds-user.lua")
}

// Install writes (or replaces) the steno managed block in bindsPath and
// returns the updated file contents' diff-relevant block.
func Install(bindsPath, exe string, p Parsed) (string, error) {
	if exe == "" {
		return "", fmt.Errorf("hotkey: executable path is empty")
	}
	if _, err := os.Stat(exe); err != nil {
		return "", fmt.Errorf("hotkey: executable %s: %w", exe, err)
	}

	liveDir := filepath.Dir(exe)
	liveBin := filepath.Join(liveDir, "steno-live")
	block := beginMarker + "\n" +
		"hl.unbind(" + quote(p.String()) + ")\n" +
		BindLine(p, exe) + "\n" +
		"hl.window_rule({ match = { class = \"steno-live\" }, float = true, pin = true, size = { 400, 200 } })\n" +
		endMarker + "\n"
	_ = liveBin

	raw, err := os.ReadFile(bindsPath)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	updated := replaceBlock(string(raw), block)

	if err := os.MkdirAll(filepath.Dir(bindsPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(bindsPath, []byte(updated), 0o644); err != nil {
		return "", err
	}
	return block, nil
}

// replaceBlock swaps the managed block (markers included) or appends it.
func replaceBlock(content, block string) string {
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
