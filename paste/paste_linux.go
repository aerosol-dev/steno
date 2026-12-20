//go:build linux

// Linux paste: wl-copy + Hyprland IPC keystroke injection.
//
// Wayland security model: a client cannot inject input into other clients.
// Only the compositor can. So we ask Hyprland over its IPC socket to send
// the paste chord to the focused window. No hyprctl process is spawned.
package paste

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"steno/hyprland"
	"steno/internal/x11"
	"steno/platform"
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
	env := platform.Detect()
	if env.Desktop == "Hyprland" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := hyprland.New()
		if err != nil {
			return fmt.Errorf("paste: %w", err)
		}
		if err := c.FocusWindow(ctx, addr); err != nil {
			return fmt.Errorf("paste: focus %s: %w", addr, err)
		}
		return nil
	}
	if env.Session == "x11" {
		if err := x11.FocusWindow(addr); err != nil {
			return fmt.Errorf("paste: focus %s: %w", addr, err)
		}
		return nil
	}
	return errors.New("paste: focus handback is unavailable on this desktop")
}

// FocusedWindow exposes the compositor's focused window (class + address)
// for callers that need to remember it (the live overlay's paste target).
func FocusedWindow() (class, addr string, err error) { return activeWindow() }

// activeWindow asks the compositor for the focused window's class and
// address. Non-Hyprland Wayland does not expose another window's class or
// address; callers treat that as an empty focus snapshot (the paste chord
// still goes to the focused app through the portal or X11).
func activeWindow() (class, addr string, err error) {
	env := platform.Detect()
	if env.Desktop == "Hyprland" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := hyprland.New()
		if err != nil {
			return "", "", fmt.Errorf("paste: %w", err)
		}
		w, err := c.ActiveWindow(ctx)
		if err != nil {
			return "", "", fmt.Errorf("paste: %w", err)
		}
		return w.Class, w.Address, nil
	}
	if env.Session == "x11" {
		return x11.ActiveWindow()
	}
	return "", "", errors.New("paste: focused-window lookup is unavailable on this desktop")
}

func sendChordWith(ctx context.Context, c *hyprland.Client, mods, addr string) error {
	if err := c.SendShortcut(ctx, strings.Fields(mods), "v", "address:"+addr); err != nil {
		return fmt.Errorf("paste: keystroke: %w", err)
	}
	return nil
}

// sendKeystroke sends the paste chord to a specific window through the
// compositor IPC socket.
//
// CRITICAL Hyprland semantic: send_shortcut's `window` argument is a FILTER,
// not a router - the chord is only delivered if that window IS focused.
// For an unfocused target we must focus it first, yield briefly, then paste.
// This is why PasteTo takes the address.
func sendKeystroke(ctx context.Context, mods, addr string) error {
	c, err := hyprland.New()
	if err != nil {
		return fmt.Errorf("paste: %w", err)
	}

	// Paste only reaches the FOCUSED window. FAST PATH: if the target is
	// ALREADY focused (the normal case), do nothing. Dispatching focus at
	// an already-focused window makes Hyprland flicker focus, and a verify
	// loop polling that flicker fails forever (a real bug we hit).
	if win, err := c.ActiveWindow(ctx); err == nil && win.Address == addr {
		return sendChordWith(ctx, c, mods, addr)
	}

	// SLOW PATH: focus the target, then verify before firing.
	deadline := time.Now().Add(800 * time.Millisecond)
	for {
		if err := c.FocusWindow(ctx, addr); err != nil {
			return fmt.Errorf("paste: focus target: %w", err)
		}
		time.Sleep(60 * time.Millisecond)
		if win, err := c.ActiveWindow(ctx); err == nil && win.Address == addr {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("paste: could not focus target %s in time", addr)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond) // apps register input context async

	// Bounded retry: a compositor mid-reload can transiently fail.
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := sendChordWith(ctx, c, mods, addr); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("paste: keystroke: %w", lastErr)
}
