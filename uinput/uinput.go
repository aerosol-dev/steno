// Package uinput implements steno's text delivery by SIMULATED TYPING - a
// virtual keyboard. Keystrokes are indistinguishable from real typing: they
// go to the focused window through the compositor, with none of the
// clipboard/chord/focus-filter machinery of the paste path.
//
// PLATFORM FACADE (DESIGN.md pattern): this file holds the platform-neutral
// parts - the typing loop and the US-layout rune → key mapping. Each OS
// file provides the device:
//
//	uinput_linux.go   /dev/uinput evdev (ioctl, kernel event structs)
//	uinput_other.go   ErrUnsupportedOS (Windows SendInput / macOS CGEvent
//	                  are future backends behind the same tap() signature)
//
// Layout assumption: US keyboard for shifted punctuation. Unsupported
// runes (e.g. CJK, accented) are skipped - uinput types keysyms, not
// unicode. The Linux file documents the kernel-ABI encoding lessons.
package uinput

import (
	"time"
	"unicode"
)

// keyRef is one keystroke: which key (shared layout name) and whether
// SHIFT accompanies it.
type keyRef struct {
	name  string
	shift bool
}

// Typer is an open virtual keyboard device. Not safe for concurrent use.
type Typer struct {
	dev keyDevice
}

// keyDevice is the per-OS keyboard backend.
type keyDevice interface {
	tap(name string, shift bool, gap time.Duration) error
	chord(mods []string, key string) error
	close() error
}

// Open creates the virtual keyboard device.
func Open() (*Typer, error) {
	dev, err := openDevice()
	if err != nil {
		return nil, err
	}
	return &Typer{dev: dev}, nil
}

// Close destroys the virtual device.
func (t *Typer) Close() error {
	if t.dev != nil {
		return t.dev.close()
	}
	return nil
}

// PasteChord sends ONE ctrl+v through the virtual keyboard. Used as the
// paste-transport fallback where compositor chord injection is
// unavailable. Call only AFTER the hotkey grace period - a synthetic
// chord under a physically-held hotkey fires compositor binds (see
// panel delivery notes).
func PasteChord() error {
	t, err := Open()
	if err != nil {
		return err
	}
	defer t.Close()
	return t.dev.chord([]string{"leftctrl"}, "v")
}

// Type types text into the focused window. Runes outside the US keymap are
// skipped (uinput emits keysyms, not unicode - a real limitation, not a
// bug). A small gap between keystrokes keeps fast apps from dropping them.
func (t *Typer) Type(text string, gap time.Duration) error {
	if gap <= 0 {
		gap = 6 * time.Millisecond
	}
	for _, r := range text {
		switch r {
		case ' ':
			if err := t.dev.tap("space", false, gap); err != nil {
				return err
			}
			continue
		case '\n':
			if err := t.dev.tap("enter", false, gap); err != nil {
				return err
			}
			continue
		}
		// Resolution order: shifted punctuation first (by the rune
		// itself - '!' never has a lowercase form), then case-folded
		// letters/digits/unshifted punctuation.
		if name, ok := shiftedNames[r]; ok {
			if err := t.dev.tap(name, true, gap); err != nil {
				return err
			}
			continue
		}
		lower := unicode.ToLower(r)
		name, ok := keyNames[lower]
		if !ok {
			continue // unsupported rune: skipped
		}
		shift := r != lower // uppercase letter → shift chord
		if err := t.dev.tap(name, shift, gap); err != nil {
			return err
		}
	}
	return nil
}

// Supported reports whether every rune of text is typeable on this layout.
func Supported(text string) bool {
	for _, r := range text {
		switch r {
		case ' ', '\n':
			continue
		}
		if _, ok := keyName(unicode.ToLower(r)); !ok {
			return false
		}
	}
	return true
}

// keyName maps a lowercase rune to its shared layout key name. Names follow
// X keysym conventions - each platform backend maps them to native tables.
var keyNames = map[rune]string{
	'a': "a", 'b': "b", 'c': "c", 'd': "d", 'e': "e", 'f': "f", 'g': "g",
	'h': "h", 'i': "i", 'j': "j", 'k': "k", 'l': "l", 'm': "m", 'n': "n",
	'o': "o", 'p': "p", 'q': "q", 'r': "r", 's': "s", 't': "t", 'u': "u",
	'v': "v", 'w': "w", 'x': "x", 'y': "y", 'z': "z",
	'1': "1", '2': "2", '3': "3", '4': "4", '5': "5",
	'6': "6", '7': "7", '8': "8", '9': "9", '0': "0",
	'.': "period", ',': "comma", '/': "slash", ';': "semicolon",
	'\'': "apostrophe", '[': "bracketleft", ']': "bracketright",
	'\\': "backslash", '-': "minus", '=': "equal", '`': "grave",
}

// shiftedNames: runes that require SHIFT, mapped to their base key.
var shiftedNames = map[rune]string{
	'!': "1", '@': "2", '#': "3", '$': "4", '%': "5", '^': "6", '&': "7",
	'*': "8", '(': "9", ')': "0", '_': "minus", '+': "equal",
	'{': "bracketleft", '}': "bracketright", '|': "backslash",
	':': "semicolon", '"': "apostrophe", '<': "comma", '>': "period",
	'?': "slash", '~': "grave",
}

func keyName(lower rune) (string, bool) {
	if n, ok := keyNames[lower]; ok {
		return n, true
	}
	if n, ok := shiftedNames[lower]; ok {
		return n, true
	}
	return "", false
}
