//go:build linux

package hotkey

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"steno/hyprland"
	"steno/internal/x11"
	"steno/platform"
)

// BindEscape installs a bare Escape listener only for the active dictation
// session. Hyprland binds the command over IPC (the compositor owns Wayland
// keys), X11 grabs Escape on the root window, and other Wayland sessions
// return an error so the bar can continue without the shortcut.
func BindEscape(ctx context.Context, command string, onTrigger func()) (Binding, error) {
	env := platform.Detect()
	if env.Desktop == "Hyprland" {
		if strings.TrimSpace(command) == "" {
			return nil, errors.New("hotkey: empty Escape cancel command")
		}
		if err := ensureRuntimeEscapeBind(ctx, command); err != nil {
			return nil, err
		}
		return bindingFunc(func() error {
			cctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			return clearRuntimeEscapeBind(cctx)
		}), nil
	}
	if env.Session == "x11" {
		if onTrigger == nil {
			return nil, errors.New("hotkey: Escape trigger callback is missing")
		}
		closeFn, err := x11.GrabShortcut(nil, "ESCAPE", onTrigger)
		if err != nil {
			return nil, err
		}
		return bindingFunc(closeFn), nil
	}
	return nil, fmt.Errorf("hotkey: Escape cancel needs Hyprland IPC or X11 (desktop %q session %q)", env.Desktop, env.Session)
}

func ensureRuntimeEscapeBind(ctx context.Context, command string) error {
	c, err := hyprland.New()
	if err != nil {
		return err
	}
	binds, err := c.Binds(ctx)
	if err != nil {
		return err
	}
	for _, b := range binds {
		if b.Description != RuntimeEscapeBindDescription {
			continue
		}
		if err := c.Unbind(ctx, bindCombo(b)); err != nil {
			return err
		}
	}
	for _, b := range binds {
		if b.Description == RuntimeEscapeBindDescription {
			continue
		}
		if b.Submap == "" && b.ModMask == 0 && strings.EqualFold(b.Key, "ESCAPE") {
			return fmt.Errorf("hotkey: Escape already bound by the compositor")
		}
	}
	return c.Bind(ctx, "ESCAPE", command, RuntimeEscapeBindDescription)
}

func clearRuntimeEscapeBind(ctx context.Context) error {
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
		if b.Description != RuntimeEscapeBindDescription {
			continue
		}
		if err := c.Unbind(ctx, bindCombo(b)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
