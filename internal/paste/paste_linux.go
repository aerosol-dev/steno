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

// Paste puts text on the clipboard and pastes it into the focused window.
func Paste(ctx context.Context, text string) error {
	if err := setClipboard(text); err != nil {
		return fmt.Errorf("paste: clipboard: %w", err)
	}
	class, addr, err := activeWindow()
	if err != nil {
		return err
	}
	if class == "" || addr == "" {
		return ErrNoFocusedWindow
	}
	if strings.ToLower(class) == "meeting-copilot" || strings.ToLower(class) == "steno" {
		return ErrOwnWindow
	}
	return sendKeystroke(ctx, modsFor(class), addr)
}

// setClipboard pipes text into wl-copy. exec.Command with Stdin as a
// strings.Reader: the child reads our text from the pipe — no shell, no
// argument size limits.
func setClipboard(text string) error {
	if _, err := exec.LookPath("wl-copy"); err != nil {
		return errors.New("wl-copy not found in PATH")
	}
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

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

// sendKeystroke sends the paste chord to a specific window via hyprctl eval
// (the current Hyprland API). Classic-dispatcher fallback is intentionally
// absent until we meet a Hyprland older than 0.55 in practice.
func sendKeystroke(ctx context.Context, mods, addr string) error {
	if _, err := exec.LookPath("hyprctl"); err != nil {
		return fmt.Errorf("paste: hyprctl not found (is this a Hyprland session?)")
	}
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
