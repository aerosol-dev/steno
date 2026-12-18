//go:build linux

// Linux paste: wl-copy + Hyprland compositor keystroke injection.
//
// Wayland security model: a client cannot inject input into other clients.
// Only the compositor can. So we ask Hyprland (via hyprctl) to send
// Ctrl+V to the window IT considers focused. Two generations of Hyprland
// API exist; we prefer the current `hl` Lua-eval API (Hyprland 0.55+) and
// fall back to the classic dispatcher on older builds.
package paste

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// setClipboard pipes text into wl-copy. exec.Command with Stdin as a
// strings.Reader: the child reads our text from the pipe - no shell, no
// argument size limits.
func setClipboard(text string) error {
	if _, err := exec.LookPath("wl-copy"); err != nil {
		return errors.New("wl-copy not found in PATH")
	}
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// FocusWindow switches compositor focus to a window address. Used by the
// live overlay to hand focus BACK to the destination after its own window
// maps (the overlay must not hold focus while dictating).
func FocusWindow(addr string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "hyprctl", "dispatch", fmt.Sprintf(`hl.dsp.focus({ window = %q })`, "address:"+addr)).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		return fmt.Errorf("paste: focus %s: %s", addr, strings.TrimSpace(string(out)))
	}
	return nil
}

// FocusedWindow exposes the compositor's focused window (class + address)
// for callers that need to remember it (the live overlay's paste target).
func FocusedWindow() (class, addr string, err error) { return activeWindow() }

// activeWindow asks Hyprland for the focused window's class and address.
func activeWindow() (class, addr string, err error) {
	out, err := exec.Command("hyprctl", "-j", "activewindow").Output()
	if err != nil {
		return "", "", fmt.Errorf("paste: hyprctl activewindow: %w", err)
	}
	var win struct {
		Address string `json:"address"`
		Class   string `json:"class"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &win); err != nil {
		return "", "", fmt.Errorf("paste: parse activewindow: %w", err)
	}
	return win.Class, win.Address, nil
}

// sendChord fires the paste keystroke at the focused window (which the
// caller has verified is the target).
func sendChord(ctx context.Context, mods, addr string) error {
	if _, err := exec.LookPath("hyprctl"); err != nil {
		return fmt.Errorf("paste: hyprctl not found (is this a Hyprland session?)")
	}
	code := fmt.Sprintf(
		`hl.dispatch(hl.dsp.send_shortcut({mods=%q, key=%q, window=%q}))`,
		mods, "v", "address:"+addr,
	)
	out, err := exec.CommandContext(ctx, "hyprctl", "eval", code).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		return fmt.Errorf("paste: keystroke: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// sendKeystroke sends the paste chord to a specific window via hyprctl eval
// (the current Hyprland API).
//
// CRITICAL Hyprland semantic: send_shortcut's `window` argument is a FILTER,
// not a router - the chord is only delivered if that window IS focused.
// For an unfocused target we must focus it first (focusWindow dispatch),
// yield briefly, then paste. This is why PasteTo takes the address.
func sendKeystroke(ctx context.Context, mods, addr string) error {
	if _, err := exec.LookPath("hyprctl"); err != nil {
		return fmt.Errorf("paste: hyprctl not found (is this a Hyprland session?)")
	}

	// Paste only reaches the FOCUSED window - and the send_shortcut window
	// argument is a match FILTER, not a router. So: the target must be
	// focused before the chord, verified by polling.
	//
	// FAST PATH: if the target is ALREADY focused (the normal case - the
	// headless recorder never steals focus), do nothing. Dispatching focus
	// at an already-focused window makes Hyprland flicker focus, and a
	// verify loop polling that flicker fails forever (a real bug we hit).
	if cur, _, err := activeWindow(); err == nil && cur == addr {
		return sendChord(ctx, mods, addr)
	}

	// SLOW PATH: focus the target, then verify before firing.
	// NOTE the invocation form: the Lua expression goes as a SINGLE quoted
	// argument to `hyprctl dispatch` (verified working). `hyprctl eval`
	// accepts it but silently no-ops for focus changes.
	focus := fmt.Sprintf(`hl.dsp.focus({ window = %q })`, "address:"+addr)
	deadline := time.Now().Add(800 * time.Millisecond)
	for {
		if out, err := exec.CommandContext(ctx, "hyprctl", "dispatch", focus).CombinedOutput(); err != nil ||
			strings.TrimSpace(string(out)) != "ok" {
			return fmt.Errorf("paste: focus target: %s", strings.TrimSpace(string(out)))
		}
		time.Sleep(60 * time.Millisecond)
		if cur, _, err := activeWindow(); err == nil && cur == addr {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("paste: could not focus target %s in time", addr)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond) // apps register input context async

	code := fmt.Sprintf(
		`hl.dispatch(hl.dsp.send_shortcut({mods=%q, key=%q, window=%q}))`,
		mods, "v", "address:"+addr,
	)

	// Bounded retry: a compositor mid-reload can transiently fail.
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		out, err := exec.CommandContext(ctx, "hyprctl", "eval", code).Output()
		if err == nil && strings.TrimSpace(string(out)) == "ok" {
			return nil
		}
		lastErr = err
		if err == nil {
			lastErr = fmt.Errorf("hyprctl eval said: %s", strings.TrimSpace(string(out)))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("paste: keystroke: %w", lastErr)
}
