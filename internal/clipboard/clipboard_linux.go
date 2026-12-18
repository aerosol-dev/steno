//go:build linux

// Clipboard delivery for the Linux (wlroots/Hyprland) backend.
//
// Delivery model (post-grill): the transcript goes to the clipboard, a
// single compositor-injected paste chord lands it in the focused window,
// and the clipboard's previous content is restored afterwards — with the
// transcript entry deleted from cliphist so dictations don't live forever
// in clipboard history.
//
// Everything here is best-effort: the transcript is on the clipboard from
// the moment Set succeeds, so a failed paste never loses words.

package clipboard

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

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

// Save reads the current clipboard (best-effort; "" when unreadable).
func Save() string {
	out, err := exec.Command("wl-paste").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// Set writes the transcript to the clipboard.
func Set(text string) error {
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// Restore puts previous content back (best-effort).
func Restore(prev string) {
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(prev)
	_ = cmd.Run()
}

// DeleteCliphistEntry removes the transcript from cliphist history
// (best-effort; cliphist may not be running — that's fine).
func DeleteCliphistEntry(text string) {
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

var (
	chordSyntaxMu sync.Mutex
	chordSyntax   string // "lua" or "legacy" — first successful form wins
)

func modsList(mods string) []string {
	return strings.Fields(mods)
}

func upperAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToUpper(s)
	}
	return out
}

// hyprEnv returns the process env with HYPRLAND_INSTANCE_SIGNATURE
// pointing at the LIVE instance: env var if its dir exists, else the
// newest dir under XDG_RUNTIME_DIR/hypr (stale dirs from old sessions
// sort first alphabetically — never trust ls order).
func hyprEnv() ([]string, error) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = "/run/user/0"
	}
	hyprDir := filepath.Join(runtimeDir, "hypr")
	entries, err := os.ReadDir(hyprDir)
	if err != nil {
		return nil, fmt.Errorf("no hyprland instance dirs: %w", err)
	}
	best, bestMod := "", time.Time{}
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || !e.IsDir() {
			continue
		}
		if fi.ModTime().After(bestMod) {
			best, bestMod = e.Name(), fi.ModTime()
		}
	}
	if best == "" {
		return nil, fmt.Errorf("no hyprland instance dirs")
	}
	return append(os.Environ(), "HYPRLAND_INSTANCE_SIGNATURE="+best), nil
}

// SendPasteChord injects the paste keystroke via the compositor
// (hyprctl sendshortcut — native, no synthetic keyboard). Falls back to
// wtype when the dispatcher path is unavailable.
func SendPasteChord(terminal bool) error {
	mods, key := "CTRL", "V"
	if terminal {
		mods, key = "CTRL SHIFT", "V"
	}
	env, err := hyprEnv()
	if err != nil {
		env = nil
	}
	// PRIMARY: our own virtual keyboard sends ONE ctrl+v chord. The
	// compositor sendshortcut forms return success on Lua-hyprland but
	// inject nothing (their dispatch arg parser rejects the syntax), and
	// wtype may not be installed — the uinput chord is verified-working
	// here. Safety: callers run this only after the hotkey grace period,
	// and it is a single chord, not letter-typing (grill decisions).
	if err := uinput.PasteChord(); err != nil {
		return fmt.Errorf("paste chord (uinput): %w", err)
	}
	_ = env // compositor forms below retained as alternates for other setups
	// Compositor-native: hyprland injects the chord into the focused
	// window. Two syntaxes exist — Lua-hyprland wants a Lua expression
	// (hl.dsp.send_shortcut), classic builds want sendshortcut args.
	// Try both, cache the winner (hyprwhspr's ladder, ported).
	modsLua := strings.Join(upperAll(modsList(mods)), " + ")
	lua := fmt.Sprintf(
		"hl.dsp.send_shortcut({ mods = %q, key = %q, window = %q })",
		modsLua, key, "activewindow")
	legacy := strings.Join(upperAll(modsList(mods)), " ") + ", " + key + ", activewindow"

	chordSyntaxMu.Lock()
	preferred := chordSyntax
	chordSyntaxMu.Unlock()
	order := []string{"lua", "legacy"}
	if preferred == "legacy" {
		order = []string{"legacy", "lua"}
	}
	for _, syntax := range order {
		var args []string
		if syntax == "lua" {
			args = []string{"dispatch", lua}
		} else {
			args = []string{"dispatch", "sendshortcut", legacy}
		}
		cmd := exec.Command("hyprctl", args...)
		cmd.Env = env
		out, cerr := cmd.CombinedOutput()
		if cerr == nil && !strings.Contains(strings.ToLower(string(out)), "invalid dispatcher") &&
			!strings.Contains(string(out), "expected") {
			chordSyntaxMu.Lock()
			chordSyntax = syntax
			chordSyntaxMu.Unlock()
			return nil
		}
	}
	// Fallback: wtype (virtual-keyboard protocol, compositor-gated).
	var wtype *exec.Cmd
	if terminal {
		wtype = exec.Command("wtype", "-M", "ctrl", "-M", "shift", "-k", key,
			"-m", "ctrl", "-m", "shift")
	} else {
		wtype = exec.Command("wtype", "-M", "ctrl", "-k", key, "-m", "ctrl")
	}
	if werr := wtype.Run(); werr != nil {
		return fmt.Errorf("paste chord: sendshortcut: %v, wtype: %w", err, werr)
	}
	return nil
}

// ScheduleAfterlife restores the previous clipboard and scrubs cliphist
// after a grace period, so the transcript doesn't sit in history forever.
func ScheduleAfterlife(prev, transcript string) {
	go func() {
		time.Sleep(10 * time.Second)
		Restore(prev)
		DeleteCliphistEntry(transcript)
	}()
}
