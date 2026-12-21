// Package hotkey bridges config (the desired shortcut) and the compositor
// (which actually owns global keys on Wayland).
//
// Key fact this package encodes: on Wayland, a client cannot grab global
// hotkeys - the compositor owns them. So "configuring a hotkey" means
// generating/refreshing a compositor bind that execs `steno record`, not
// registering with the OS. The bind lives in a MANAGED BLOCK (marker
// comments) inside the user's Hyprland binds file, so re-running install
// updates it in place instead of duplicating.
package hotkey

import (
	"fmt"
	"strings"
)

// Modifiers steno accepts in a hotkey string. The compositor understands
// these names natively, so we pass them through unchanged (normalized to
// uppercase, " + " joined).
var validModifiers = map[string]bool{
	"SUPER": true, "ALT": true, "CTRL": true, "SHIFT": true,
	"CODE": true, // Hyprland keycodes/syms are allowed as the final token
}

// canonicalModifier maps the OS-specific display names shown in Settings
// back to the stored canonical modifier. Windows displays SUPER as WIN and
// macOS as CMD; accepting them on input keeps Apply working unchanged.
func canonicalModifier(tok string) string {
	switch tok {
	case "WIN", "WINDOWS", "CMD", "COMMAND", "META":
		return "SUPER"
	default:
		return tok
	}
}

// Parsed is a normalized hotkey: ["SUPER", "SHIFT", "D"].
type Parsed []string

// Parse splits and validates "SUPER + SHIFT + D"-style strings.
//
// Rules: tokens separated by "+", all but the last must be known modifiers,
// the last token is the key (a single character or a keysym name). Parsing
// strictly here means a typo fails at config load, not silently at bind
// install.
func Parse(h string) (Parsed, error) {
	h = strings.TrimSpace(h)
	if h == "" {
		return nil, fmt.Errorf("hotkey: empty")
	}
	tokens := strings.Split(h, "+")
	var out Parsed
	for i, raw := range tokens {
		tok := strings.ToUpper(strings.TrimSpace(raw))
		if tok == "" {
			return nil, fmt.Errorf("hotkey: empty token in %q", h)
		}
		last := i == len(tokens)-1
		if !last {
			tok = canonicalModifier(tok)
			if !validModifiers[tok] {
				return nil, fmt.Errorf("hotkey: %q is not a modifier (valid: SUPER ALT CTRL SHIFT)", tok)
			}
		}
		if last && len(out) == 0 {
			return nil, fmt.Errorf("hotkey: %q needs at least one modifier before the key", h)
		}
		out = append(out, tok)
	}
	return out, nil
}

// String renders the normalized form, e.g. "SUPER + SHIFT + D".
func (p Parsed) String() string { return strings.Join(p, " + ") }
