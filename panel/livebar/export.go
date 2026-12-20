//go:build linux

package main

/*
#include "barui.h"
*/
import "C"

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"steno/hyprland"
	"steno/panel/bar"
)

var appController *bar.Controller

//export goBarUIQuit
func goBarUIQuit() {
	if appController != nil {
		appController.Quit()
	}
}

var (
	barHyprMu  sync.Mutex
	barHypr    *hyprland.Client
	barWinAddr string
	lastFocus  string
	dragFocus  string
)

func hyprClient() *hyprland.Client {
	barHyprMu.Lock()
	defer barHyprMu.Unlock()
	if barHypr != nil {
		return barHypr
	}
	c, err := hyprland.New()
	if err != nil {
		return nil
	}
	barHypr = c
	return barHypr
}

func ownPID() int { return os.Getpid() }

// startFocusTracker remembers the last focused application window while
// the bar exists, so dragging the plain fallback can hand keyboard focus
// straight back after Hyprland focuses the bar on mouse down.
func startFocusTracker() {
	c := hyprClient()
	if c == nil {
		return
	}
	go func() {
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			ctx, cancel := hyprContext()
			w, err := c.ActiveWindow(ctx)
			cancel()
			if err != nil || w.Address == "" || strings.EqualFold(strings.TrimSpace(w.Class), "steno-live") {
				continue
			}
			barHyprMu.Lock()
			lastFocus = w.Address
			barHyprMu.Unlock()
		}
	}()
}

func hyprContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 350*time.Millisecond)
}

func findBarWindow(ctx context.Context, c *hyprland.Client) (string, error) {
	clients, err := c.Clients(ctx)
	if err != nil {
		return "", err
	}
	fallback := ""
	for _, w := range clients {
		if !strings.EqualFold(strings.TrimSpace(w.Class), "steno-live") {
			continue
		}
		if !w.Visible || w.Hidden {
			continue
		}
		if w.PID == ownPID() {
			return w.Address, nil
		}
		if fallback == "" {
			fallback = w.Address
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", errors.New("steno-live window not found")
}

//export goBarUIMovePlain
func goBarUIMovePlain(x, y C.int) C.int {
	c := hyprClient()
	if c == nil {
		return 0
	}
	ctx, cancel := hyprContext()
	defer cancel()
	barHyprMu.Lock()
	addr := barWinAddr
	barHyprMu.Unlock()
	move := func(address string) error {
		return c.MoveWindow(ctx, address, int(x), int(y))
	}
	if addr != "" {
		if err := move(addr); err == nil {
			return 1
		}
	}
	addr, err := findBarWindow(ctx, c)
	if err != nil {
		return 0
	}
	if err := move(addr); err != nil {
		return 0
	}
	barHyprMu.Lock()
	barWinAddr = addr
	barHyprMu.Unlock()
	return 1
}

const cursorUnavailable = C.longlong(-1 << 63)

//export goBarUICursorPos
func goBarUICursorPos() C.longlong {
	c := hyprClient()
	if c == nil {
		return cursorUnavailable
	}
	ctx, cancel := hyprContext()
	defer cancel()
	x, y, err := c.CursorPos(ctx)
	if err != nil {
		return cursorUnavailable
	}
	packed := (uint64(uint32(int32(x))) << 32) | uint64(uint32(int32(y)))
	return C.longlong(int64(packed))
}

//export goBarUISavePosition
func goBarUISavePosition(x, y C.int) {
	if err := bar.SavePosition(bar.Position{X: int(x), Y: int(y)}); err != nil {
		bar.Logf("bar position save failed: %v", err)
	}
}

//export goBarUIHover
func goBarUIHover() {
	c := hyprClient()
	if c == nil {
		return
	}
	ctx, cancel := hyprContext()
	defer cancel()
	w, err := c.ActiveWindow(ctx)
	if err != nil || w.Address == "" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(w.Class), "steno-live") {
		return
	}
	barHyprMu.Lock()
	lastFocus = w.Address
	barHyprMu.Unlock()
}

func restoreFocusIfBarActive(c *hyprland.Client, target string) {
	if target == "" {
		return
	}
	ctx, cancel := hyprContext()
	defer cancel()
	w, err := c.ActiveWindow(ctx)
	if err == nil && w.Address != "" && !strings.EqualFold(strings.TrimSpace(w.Class), "steno-live") {
		return
	}
	_ = c.FocusWindow(ctx, target)
}

//export goBarUIDragStart
func goBarUIDragStart() {
	c := hyprClient()
	if c == nil {
		return
	}
	ctx, cancel := hyprContext()
	defer cancel()
	w, err := c.ActiveWindow(ctx)
	if err == nil && w.Address != "" && !strings.EqualFold(strings.TrimSpace(w.Class), "steno-live") {
		barHyprMu.Lock()
		lastFocus = w.Address
		dragFocus = w.Address
		barHyprMu.Unlock()
		return
	}
	barHyprMu.Lock()
	target := lastFocus
	dragFocus = target
	barHyprMu.Unlock()
	// Hyprland focuses the plain fallback on mouse down. Keyboard focus is
	// restored when the drag ends, after the pointer grab is released.
}

//export goBarUIDragEnd
func goBarUIDragEnd() {
	c := hyprClient()
	if c == nil {
		return
	}
	barHyprMu.Lock()
	target := dragFocus
	dragFocus = ""
	barHyprMu.Unlock()
	if target == "" {
		return
	}
	restoreFocusIfBarActive(c, target)
}
