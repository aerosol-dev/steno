package main

import (
	"strings"
	"time"

	"steno/paste"
)

// focusedWindow is the compositor's focused-window snapshot. Only the
// fields needed for handback and diagnostics are kept.
type focusedWindow struct {
	Class   string
	Address string
}

func (w focusedWindow) isDictationBar() bool {
	return strings.EqualFold(strings.TrimSpace(w.Class), "steno-live")
}

// captureFocusTarget remembers the destination that must stay focused when
// the resident bar appears. An explicit target (older start command) wins.
// An active bar or another own-window snapshot is ignored.
func captureFocusTarget(targetAddr string, active focusedWindow) focusedWindow {
	if addr := strings.TrimSpace(targetAddr); addr != "" {
		return focusedWindow{Address: addr}
	}
	if active.Address == "" || active.isDictationBar() {
		return focusedWindow{}
	}
	return active
}

// focusRestoreAddress returns the destination address to hand focus back
// to only when the bar itself stole it. If the user moved focus to another
// app, leave it alone.
func focusRestoreAddress(target, current focusedWindow) (string, bool) {
	if target.Address == "" || target.Address == current.Address {
		return "", false
	}
	if !current.isDictationBar() {
		return "", false
	}
	return target.Address, true
}

// logFocusedWindow records active-window diagnostics around bar show/hide
// and paste. The returned snapshot lets callers avoid a second IPC query.
func (a *App) logFocusedWindow(stage string) focusedWindow {
	class, addr, err := paste.FocusedWindow()
	if err != nil {
		liveLog("focus %s: error=%v", stage, err)
		return focusedWindow{}
	}
	liveLog("focus %s: class=%q addr=%s", stage, class, addr)
	return focusedWindow{Class: class, Address: addr}
}

// restoreStolenFocus is the fallback for a compositor that ignores the
// no_focus rule. It polls briefly after WindowShow, restores only if focus
// landed on the bar, and never overrides a focus change to another app.
func (a *App) restoreStolenFocus(target focusedWindow) {
	delays := []time.Duration{50 * time.Millisecond, 150 * time.Millisecond}
	for _, delay := range delays {
		time.Sleep(delay)
		stage := "after show +" + delay.String()
		current := a.logFocusedWindow(stage)
		addr, ok := focusRestoreAddress(target, current)
		if !ok {
			continue
		}
		liveLog("focus restore -> %s (stolen by %q %s)", addr, current.Class, current.Address)
		if err := paste.FocusWindow(addr); err != nil {
			liveLog("focus restore failed: %v", err)
			return
		}
		a.logFocusedWindow("after restore")
		return
	}
}
