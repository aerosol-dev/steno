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
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"steno/hyprland"
	"steno/uinput"
)

// TerminalClasses get Ctrl+Shift+V; everything else gets Ctrl+V.
var terminalClasses = map[string]bool{
	"ghostty": true, "kitty": true, "alacritty": true, "foot": true,
	"wezterm": true, "Alacritty": true, "org.wezfurlong.wezterm": true,
	"com.mitchellh.ghostty": true,
}

// IsTerminalClass reports whether a window class wants Ctrl+Shift+V.
func IsTerminalClass(class string) bool {
	return terminalClasses[class]
}

// DeleteCliphistEntry removes the transcript from cliphist history
// (best-effort; cliphist may not be running - that's fine).
func DeleteCliphistEntry(text string) {
	// cliphist is a host tool; inside Flatpak there is no host clipboard
	// manager to scrub (and the binary is not in the sandbox).
	if os.Getenv("FLATPAK_ID") != "" {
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

// chordTransport reads STENO_CHORD:
//
//	auto (default): uinput virtual keyboard first; if that fails, the
//	                Hyprland IPC compositor chord, then wtype.
//	uinput:         only the virtual keyboard (no compositor fallback).
//	compositor:     only the Hyprland IPC chord (no /dev/uinput access -
//	                used by Flatpak and sandboxed builds).
func chordTransport() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("STENO_CHORD"))) {
	case "uinput":
		return "uinput"
	case "compositor":
		return "compositor"
	case "auto":
		return "auto"
	}
	// Flatpak sandboxes usually lack /dev/uinput access (Flatpak cannot
	// grant it), so default to the Hyprland IPC chord there.
	if os.Getenv("FLATPAK_ID") != "" {
		return "compositor"
	}
	return "auto"
}

// SendPasteChord injects ONE paste keystroke into the focused window.
// Transport order matters: only one transport ever runs per call. Running
// uinput and the compositor chord both pasted twice on Hyprland builds
// where hl.dsp.send_shortcut injects. Callers run this only after the
// hotkey grace period.
func SendPasteChord(terminal bool) error {
	mods := []string{"CTRL"}
	if terminal {
		mods = append(mods, "SHIFT")
	}
	mode := chordTransport()

	var uerr error
	if mode == "uinput" || mode == "auto" {
		// PRIMARY: our own virtual keyboard sends ONE chord.
		uerr = uinput.PasteChord()
		if uerr == nil {
			return nil
		}
		if mode == "uinput" {
			return fmt.Errorf("paste chord (uinput): %w", uerr)
		}
	}

	// Hyprland IPC compositor chord: one socket request, no process spawn.
	var cerr error
	if c, err := hyprland.New(); err != nil {
		cerr = err
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		cerr = c.SendShortcut(ctx, mods, "v", "activewindow")
		cancel()
		if cerr == nil {
			return nil
		}
	}
	if mode == "compositor" {
		return fmt.Errorf("paste chord (compositor): %w", cerr)
	}

	// auto mode, last resort: wtype (virtual-keyboard protocol).
	var wtype *exec.Cmd
	if terminal {
		wtype = exec.Command("wtype", "-M", "ctrl", "-M", "shift", "-k", "V",
			"-m", "ctrl", "-m", "shift")
	} else {
		wtype = exec.Command("wtype", "-M", "ctrl", "-k", "V", "-m", "ctrl")
	}
	if werr := wtype.Run(); werr != nil {
		return fmt.Errorf("paste chord: uinput: %v, compositor: %v, wtype: %w", uerr, cerr, werr)
	}
	return nil
}
