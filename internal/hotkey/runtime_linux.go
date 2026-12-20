//go:build linux

// Runtime hotkey binding over Hyprland IPC.
//
// The steno app owns the shortcut while it is open: Startup calls
// EnsureRuntimeBind (hl.bind over the Hyprland socket) and Shutdown calls
// ClearRuntimeBind (hl.unbind). This needs no host config edit, works
// inside Flatpak, and disappears when the app closes. Runtime binds are
// session-scoped: a Hyprland config reload clears them too.
package hotkey

import (
	"context"
	"fmt"
	"strings"

	"steno/hyprland"
)

const (
	// dictationBarRuleName tags the runtime window rule added by the live
	// bar so it can be replaced on restart.
	dictationBarRuleName = "steno-live-runtime"

	// StaticBindDescription is the description older host installs wrote
	// into Hyprland config for the managed bind line.
	StaticBindDescription = "steno dictation"
	// RuntimeBindDescription tags the session bind added by the app so a
	// later startup or shutdown removes only our own runtime bind.
	RuntimeBindDescription = "steno dictation (app)"
)

// Hyprland modifier mask bits used by j/binds.
const (
	maskShift = 1
	maskCtrl  = 4
	maskAlt   = 8
	maskSuper = 64
)

// EnsureRuntimeBind makes sure p is bound in Hyprland to recordCmd by the
// app. Stale runtime binds from an earlier run/config are removed first.
// If another bind already owns the same global combo (a legacy static
// steno bind or a user bind), it is left alone.
func EnsureRuntimeBind(ctx context.Context, p Parsed, recordCmd string) error {
	if recordCmd == "" {
		return fmt.Errorf("hotkey: empty record command")
	}
	c, err := hyprland.New()
	if err != nil {
		return err
	}
	binds, err := c.Binds(ctx)
	if err != nil {
		return err
	}
	for _, b := range binds {
		if b.Description != RuntimeBindDescription {
			continue
		}
		if err := c.Unbind(ctx, bindCombo(b)); err != nil {
			return err
		}
	}
	for _, b := range binds {
		if b.Description == RuntimeBindDescription {
			continue
		}
		if b.Submap == "" && bindMatches(b, p) {
			return nil
		}
	}
	return c.Bind(ctx, p.String(), recordCmd, RuntimeBindDescription)
}

// ClearRuntimeBind removes any runtime bind the app added. Missing
// Hyprland IPC (app closing after compositor exit) is not an error.
func ClearRuntimeBind(ctx context.Context) error {
	c, err := hyprland.New()
	if err != nil {
		return err
	}
	binds, err := c.Binds(ctx)
	if err != nil {
		return err
	}
	var firstErr error
	for _, b := range binds {
		if b.Description != RuntimeBindDescription {
			continue
		}
		if err := c.Unbind(ctx, bindCombo(b)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func bindMatches(b hyprland.Binding, p Parsed) bool {
	if len(p) < 2 {
		return false
	}
	wantMask := 0
	for _, mod := range p[:len(p)-1] {
		switch mod {
		case "SHIFT":
			wantMask |= maskShift
		case "CTRL":
			wantMask |= maskCtrl
		case "ALT":
			wantMask |= maskAlt
		case "SUPER":
			wantMask |= maskSuper
		default:
			return false
		}
	}
	return b.ModMask == wantMask && strings.EqualFold(b.Key, p[len(p)-1])
}

// bindCombo reconstructs a Lua combo string ("SUPER + SHIFT + D") from a
// j/binds entry so hl.unbind can remove a stale runtime bind.
func bindCombo(b hyprland.Binding) string {
	var parts []string
	if b.ModMask&maskSuper != 0 {
		parts = append(parts, "SUPER")
	}
	if b.ModMask&maskCtrl != 0 {
		parts = append(parts, "CTRL")
	}
	if b.ModMask&maskAlt != 0 {
		parts = append(parts, "ALT")
	}
	if b.ModMask&maskShift != 0 {
		parts = append(parts, "SHIFT")
	}
	parts = append(parts, strings.ToUpper(b.Key))
	return strings.Join(parts, " + ")
}

// dictationBarRuntimeLua disables the previous runtime rule handle and
// installs the current bar rule. Keeping the handle in Hyprland's Lua
// state means a resident restart replaces the rule instead of stacking
// duplicates, and Shutdown can disable it.
func dictationBarRuntimeLua() string {
	rule := strings.Replace(dictationBarRule, "hl.window_rule({",
		`hl.window_rule({ name = "`+dictationBarRuleName+`",`, 1)
	return `if _G.__steno_live_rule then _G.__steno_live_rule:set_enabled(false) end; ` +
		`_G.__steno_live_rule = ` + rule
}

// EnsureDictationBarRule installs the no_focus window rule over Hyprland
// IPC. Unlike the file installer this works inside Flatpak, where the
// host's Hyprland config is not writable.
func EnsureDictationBarRule(ctx context.Context) error {
	c, err := hyprland.New()
	if err != nil {
		return err
	}
	return c.Eval(ctx, dictationBarRuntimeLua())
}

// ClearDictationBarRule disables the runtime rule when the resident bar
// exits. Missing Hyprland IPC is not an error.
func ClearDictationBarRule(ctx context.Context) error {
	c, err := hyprland.New()
	if err != nil {
		return err
	}
	return c.Eval(ctx, `if _G.__steno_live_rule then _G.__steno_live_rule:set_enabled(false); _G.__steno_live_rule = nil end`)
}
