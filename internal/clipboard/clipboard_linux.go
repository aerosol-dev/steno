//go:build linux

// Clipboard delivery for the Linux (wlroots/Hyprland) backend.
//
// Delivery model (post-grill): the transcript goes to the clipboard, a
// single compositor-injected paste chord lands it in the focused window,
// and the clipboard's previous content is restored afterwards - with the
// transcript entry deleted from cliphist so dictations don't live forever
// in clipboard history.
//
// Clipboard reads/writes live in the panel via Wails' in-process GTK
// clipboard; this package owns the chord transport and cliphist scrub.
// Everything here is best-effort so a failed paste never loses words.

package clipboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"steno/hyprland"
	"steno/internal/portalinput"
	"steno/internal/x11"
	"steno/platform"
	"steno/uinput"
)

// TerminalClasses get Ctrl+Shift+V; everything else gets Ctrl+V.
var terminalClasses = map[string]bool{
	"ghostty": true, "kitty": true, "alacritty": true, "foot": true,
	"wezterm": true, "org.wezfurlong.wezterm": true,
	"com.mitchellh.ghostty": true, "gnome-terminal": true,
	"gnome-terminal-server": true, "org.gnome.terminal": true,
	"konsole": true, "xterm": true, "xterm-256color": true,
	"urxvt": true, "rxvt": true, "terminator": true, "tilix": true,
	"xfce4-terminal": true, "kgx": true, "st": true, "st-256color": true,
}

// IsTerminalClass reports whether a window class wants Ctrl+Shift+V.
func IsTerminalClass(class string) bool {
	if terminalClasses[class] {
		return true
	}
	return terminalClasses[strings.ToLower(class)]
}

// DeleteCliphistEntry removes the transcript from cliphist history
// (best-effort; cliphist may not be running - that's fine).
func DeleteCliphistEntry(text string) {
	// cliphist is a host tool; inside Flatpak there is no host clipboard
	// manager to scrub (and the binary is not in the sandbox).
	if os.Getenv("FLATPAK_ID") != "" || platform.Detect().Desktop != "Hyprland" {
		return
	}
	needle := text
	if len(needle) > 40 {
		needle = needle[:40]
	}
	list, err := exec.Command("cliphist", "list").Output()
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(list), "\n") {
		if strings.Contains(line, needle) {
			del := exec.Command("cliphist", "delete")
			del.Stdin = strings.NewReader(line + "\n")
			_ = del.Run()
			break
		}
	}
}

// normalizeChordOverride validates the STENO_CHORD transport override.
func normalizeChordOverride(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "uinput":
		return "uinput"
	case "compositor":
		return "compositor"
	case "auto":
		return "auto"
	}
	return "auto"
}

// chordTransportFor resolves auto transport for a session. Flatpak cannot
// use /dev/uinput, so it defaults to the compositor chord there.
func chordTransportFor(override string, flatpak bool) string {
	mode := normalizeChordOverride(override)
	if mode != "auto" {
		return mode
	}
	if flatpak {
		return "compositor"
	}
	return "auto"
}

// chordTransport reads STENO_CHORD for the current session:
//
//	auto (default): uinput virtual keyboard first; if that fails, the
//	                Hyprland IPC compositor chord, then wtype.
//	uinput:         only the virtual keyboard (no compositor fallback).
//	compositor:     only the Hyprland IPC chord (no /dev/uinput access -
//	                used by Flatpak and sandboxed builds).
func chordTransport() string {
	return chordTransportFor(os.Getenv("STENO_CHORD"), os.Getenv("FLATPAK_ID") != "")
}

type chordEnv struct {
	Desktop  string
	Session  string
	Flatpak  bool
	Override string
}

// chordPlan picks ordered paste transport names for a detected desktop.
// Hyprland keeps the existing auto/uinput/compositor ladder; X11 uses XTEST;
// non-Hyprland Wayland uses the RemoteDesktop portal with wtype as fallback.
func chordPlan(env chordEnv) []string {
	if env.Desktop == "Hyprland" {
		switch chordTransportFor(env.Override, env.Flatpak) {
		case "uinput":
			return []string{"uinput"}
		case "compositor":
			return []string{"compositor"}
		default:
			return []string{"uinput", "compositor", "wtype"}
		}
	}
	switch env.Session {
	case "x11":
		return []string{"x11-xtest"}
	case "wayland":
		return []string{"portal-remote-desktop", "wtype"}
	default:
		return []string{"portal-remote-desktop", "wtype"}
	}
}

type chordSender interface {
	Name() string
	Send(terminal bool) error
}

type chordFunc struct {
	name string
	send func(bool) error
}

// fatalChordError stops transport fallback (for example when the user
// explicitly denied the RemoteDesktop portal permission).
type fatalChordError struct{ err error }

func (e fatalChordError) Error() string { return e.err.Error() }
func (e fatalChordError) Unwrap() error { return e.err }

func (c chordFunc) Name() string             { return c.name }
func (c chordFunc) Send(terminal bool) error { return c.send(terminal) }

func runChordSenders(terminal bool, senders []chordSender) error {
	if len(senders) == 0 {
		return fmt.Errorf("paste chord: no transport available")
	}
	var failures []string
	for _, s := range senders {
		err := s.Send(terminal)
		if err == nil {
			return nil
		}
		var fatal fatalChordError
		if errors.As(err, &fatal) {
			return err
		}
		failures = append(failures, s.Name()+": "+err.Error())
	}
	return fmt.Errorf("paste chord failed (%s)", strings.Join(failures, "; "))
}

func realChordSender(name string) chordSender {
	switch name {
	case "uinput":
		return chordFunc{name: name, send: func(bool) error { return uinput.PasteChord() }}
	case "compositor":
		return chordFunc{name: name, send: sendHyprlandChord}
	case "wtype":
		return chordFunc{name: name, send: sendWtypeChord}
	case "x11-xtest":
		return chordFunc{name: name, send: func(terminal bool) error { return x11.SendPasteChord(terminal) }}
	case "portal-remote-desktop":
		return chordFunc{name: name, send: func(terminal bool) error {
			err := portalinput.SendPasteChord(terminal)
			if errors.Is(err, portalinput.ErrPermDenied) {
				return fatalChordError{err: err}
			}
			return err
		}}
	default:
		return chordFunc{name: name, send: func(bool) error { return fmt.Errorf("unknown transport %q", name) }}
	}
}

func sendHyprlandChord(terminal bool) error {
	mods := []string{"CTRL"}
	if terminal {
		mods = append(mods, "SHIFT")
	}
	c, err := hyprland.New()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return c.SendShortcut(ctx, mods, "v", "activewindow")
}

func sendWtypeChord(terminal bool) error {
	var cmd *exec.Cmd
	if terminal {
		cmd = exec.Command("wtype", "-M", "ctrl", "-M", "shift", "-k", "V",
			"-m", "ctrl", "-m", "shift")
	} else {
		cmd = exec.Command("wtype", "-M", "ctrl", "-k", "V", "-m", "ctrl")
	}
	return cmd.Run()
}

// Close releases any long-lived input backend session (for example the
// RemoteDesktop portal session). Safe to call on shutdown.
func Close() {
	_ = portalinput.Close()
}

// SendPasteChord injects ONE paste keystroke into the focused window using
// the selected backend for the current desktop.
func SendPasteChord(terminal bool) error {
	env := platform.Detect()
	plan := chordPlan(chordEnv{
		Desktop:  env.Desktop,
		Session:  env.Session,
		Flatpak:  env.Flatpak,
		Override: os.Getenv("STENO_CHORD"),
	})
	senders := make([]chordSender, 0, len(plan))
	for _, name := range plan {
		senders = append(senders, realChordSender(name))
	}
	return runChordSenders(terminal, senders)
}
