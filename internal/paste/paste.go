// Package paste delivers transcribed text into the focused window.
//
// Two-step delivery, the same recipe hyprwhspr-rs and OpenWhisper use:
//  1. put the text on the clipboard (wl-copy)
//  2. synthesize a paste keystroke INTO the focused window, via the
//     compositor (Wayland clients cannot send input to other windows
//     directly — only the compositor can)
//
// Terminals need Ctrl+Shift+V instead of Ctrl+V (Ctrl+V reaches the shell
// as a control character), so the focused window's class decides the
// modifier set.
package paste

import (
	"errors"
	"strings"
)

// ErrUnsupportedOS is returned on platforms without a paste implementation.
var ErrUnsupportedOS = errors.New("paste: not implemented on this OS yet")

// ErrNoFocusedWindow is returned when the compositor reports no focused
// window (e.g. the desktop itself had focus).
var ErrNoFocusedWindow = errors.New("paste: no focused window — focus the destination app first")

// ErrOwnWindow is returned when the focused window is steno's own UI —
// pasting there would be pointless.
var ErrOwnWindow = errors.New("paste: focus the destination app, not the steno panel")

// terminalClasses are window classes whose paste chord is Ctrl+Shift+V.
// Matched case-insensitively against the compositor's window class.
// Extend as you encounter terminals that misbehave.
var terminalClasses = map[string]bool{
	"foot": true, "kitty": true, "alacritty": true, "ghostty": true,
	"com.mitchellh.ghostty": true, "wezterm": true,
	"org.wezfurlong.wezterm": true, "xterm": true, "xterm-256color": true,
	"konsole": true, "org.gnome.terminal": true,
	"gnome-terminal-server": true, "st": true, "st-256color": true,
	"urxvt": true, "rxvt": true, "terminator": true, "tilix": true,
}

// modsFor returns the modifier string for a window class.
// Pure function so tests cover the decision without a compositor.
func modsFor(class string) string {
	class = strings.ToLower(class)
	if terminalClasses[class] {
		return "CTRL SHIFT"
	}
	return "CTRL"
}
