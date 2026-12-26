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
	// StaticBindDescription is the description older host installs wrote
	// into Hyprland config for the managed bind line.
	StaticBindDescription = "steno dictation"
	// RuntimeBindDescription tags the session press bind added by the app
	// in toggle mode, so a later startup or shutdown removes only our own
	// runtime binds.
	RuntimeBindDescription = "steno dictation (app)"
	// RuntimeHoldPressDescription tags the press bind in hold-to-talk mode.
	RuntimeHoldPressDescription = "steno dictation (app hold)"
	// RuntimeHoldReleaseDescription tags the release bind in hold mode.
	RuntimeHoldReleaseDescription = "steno stop (app hold)"
	// RuntimeEscapeBindDescription tags the temporary bare-Escape cancel
	// bind installed only while a dictation session is recording.
	RuntimeEscapeBindDescription = "steno cancel (dictation)"
)

func isRuntimeBindDescription(description string) bool {
	switch description {
	case RuntimeBindDescription, RuntimeHoldPressDescription,
		RuntimeHoldReleaseDescription, RuntimeEscapeBindDescription:
		return true
	}
	return false
}

// Hyprland modifier mask bits used by j/binds.
const (
	maskShift = 1
	maskCtrl  = 4
	maskAlt   = 8
	maskSuper = 64
)

// EnsureRuntimeBind makes sure p is bound to the record command(s) by the
// app. With releaseCmd empty the combo runs recordCmd on press (toggle
// mode); with both commands it installs hold-to-talk: press runs pressCmd
// and key release runs releaseCmd. Stale runtime binds from an earlier
// run/config or mode are removed first. If another bind already owns the
// same global combo (a legacy static steno bind or a user bind), it is
// left alone.
func EnsureRuntimeBind(ctx context.Context, p Parsed, pressCmd, releaseCmd string) error {
	if pressCmd == "" {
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
	// Already bound by this app in the current mode: repeated calls are a
	// cheap no-op so a watcher can restore binds after a Hyprland config
	// reload.
	pressBound := false
	releaseBound := false
	for _, b := range binds {
		if bindMatches(b, p) {
			if releaseCmd == "" && b.Description == RuntimeBindDescription {
				pressBound = true
			}
			if releaseCmd != "" && b.Description == RuntimeHoldPressDescription {
				pressBound = true
			}
			if releaseCmd != "" && b.Description == RuntimeHoldReleaseDescription {
				releaseBound = true
			}
		}
	}
	if pressBound && (releaseCmd == "" || releaseBound) {
		return nil
	}
	for _, b := range binds {
		if !isRuntimeBindDescription(b.Description) {
			continue
		}
		if err := c.Unbind(ctx, bindCombo(b)); err != nil {
			return err
		}
	}
	for _, b := range binds {
		if isRuntimeBindDescription(b.Description) {
			continue
		}
		if b.Submap == "" && bindMatches(b, p) {
			return nil
		}
	}
	if releaseCmd == "" {
		return c.Bind(ctx, p.String(), pressCmd, RuntimeBindDescription)
	}
	if err := c.Bind(ctx, p.String(), pressCmd, RuntimeHoldPressDescription); err != nil {
		return err
	}
	return c.BindRelease(ctx, p.String(), releaseCmd, RuntimeHoldReleaseDescription)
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
		if !isRuntimeBindDescription(b.Description) {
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
