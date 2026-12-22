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
	"steno/internal/x11"
	"steno/panel/bar"
	"steno/platform"
)

var appController *bar.Controller

//export goBarUIQuit
func goBarUIQuit() {
	if appController != nil {
		appController.Quit()
	}
}

var (
	barHyprMu   sync.Mutex
	barHypr     *hyprland.Client
	barWinAddr  string
	lastFocus   string
	dragFocus   string
	dragDone    bool
	dragNoFocus bool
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

func x11Mode() bool {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		return true
	}
	if strings.EqualFold(os.Getenv("GDK_BACKEND"), "x11") {
		return true
	}
	return platform.Detect().Session == "x11"
}

func focusedWindow() (string, string, bool) {
	if c := hyprClient(); c != nil {
		ctx, cancel := hyprContext()
		defer cancel()
		w, err := c.ActiveWindow(ctx)
		if err != nil || w.Address == "" {
			return "", "", false
		}
		return w.Class, w.Address, true
	}
	if x11Mode() {
		class, addr, err := x11.ActiveWindow()
		if err != nil || addr == "" {
			return "", "", false
		}
		return class, addr, true
	}
	return "", "", false
}

func focusWindow(addr string) {
	if c := hyprClient(); c != nil {
		ctx, cancel := hyprContext()
		defer cancel()
		if err := c.FocusWindowNoWarp(ctx, addr); err != nil {
			bar.Logf("drag focus restore failed: %v", err)
		}
		return
	}
	if x11Mode() {
		_ = x11.FocusWindow(addr)
	}
}

func isBarClass(class string) bool {
	return strings.EqualFold(strings.TrimSpace(class), "steno-live")
}

// startFocusTracker remembers the last focused application window while
// the bar exists, so dragging the plain fallback can hand keyboard focus
// straight back after the desktop focuses the bar on mouse down.
func startFocusTracker() {
	if hyprClient() == nil && !x11Mode() {
		return
	}
	go func() {
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			class, addr, ok := focusedWindow()
			if !ok || addr == "" || isBarClass(class) {
				continue
			}
			barHyprMu.Lock()
			lastFocus = addr
			barHyprMu.Unlock()
		}
	}()
}

func hyprContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 350*time.Millisecond)
}

func isBarClient(w hyprland.ClientWindow) bool {
	return strings.EqualFold(strings.TrimSpace(w.Class), "steno-live") ||
		strings.EqualFold(strings.TrimSpace(w.InitialClass), "steno-live") ||
		strings.EqualFold(strings.TrimSpace(w.Title), "steno-live")
}

func findBarClient(ctx context.Context, c *hyprland.Client) (hyprland.ClientWindow, error) {
	clients, err := c.Clients(ctx)
	if err != nil {
		return hyprland.ClientWindow{}, err
	}
	barHyprMu.Lock()
	cached := barWinAddr
	barHyprMu.Unlock()
	var fallback hyprland.ClientWindow
	found := false
	for _, w := range clients {
		if !isBarClient(w) {
			continue
		}
		if w.Hidden || !w.Mapped {
			continue
		}
		if cached != "" && w.Address == cached {
			return w, nil
		}
		if w.PID == ownPID() {
			barHyprMu.Lock()
			barWinAddr = w.Address
			barHyprMu.Unlock()
			return w, nil
		}
		if !found {
			fallback = w
			found = true
		}
	}
	if found {
		barHyprMu.Lock()
		barWinAddr = fallback.Address
		barHyprMu.Unlock()
		return fallback, nil
	}
	return hyprland.ClientWindow{}, errors.New("steno-live window not found")
}

func findBarWindow(ctx context.Context, c *hyprland.Client) (string, error) {
	w, err := findBarClient(ctx, c)
	if err != nil {
		return "", err
	}
	return w.Address, nil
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
		bar.Logf("bar move: %v", err)
		return 0
	}
	if err := move(addr); err != nil {
		bar.Logf("bar move to %d,%d failed: %v", int(x), int(y), err)
		return 0
	}
	barHyprMu.Lock()
	barWinAddr = addr
	barHyprMu.Unlock()
	return 1
}

const cursorUnavailable = C.longlong(-1 << 63)

func packCoords(x, y int) C.longlong {
	packed := (uint64(uint32(int32(x))) << 32) | uint64(uint32(int32(y)))
	return C.longlong(int64(packed))
}

//export goBarUIPlainPosition
func goBarUIPlainPosition() C.longlong {
	c := hyprClient()
	if c == nil {
		return cursorUnavailable
	}
	ctx, cancel := hyprContext()
	defer cancel()
	w, err := findBarClient(ctx, c)
	if err != nil {
		return cursorUnavailable
	}
	return packCoords(w.At[0], w.At[1])
}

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
	return packCoords(x, y)
}

//export goBarUIFocusOrigin
func goBarUIFocusOrigin() C.longlong {
	c := hyprClient()
	if c == nil {
		return cursorUnavailable
	}
	ctx, cancel := hyprContext()
	defer cancel()
	mons, err := c.Monitors(ctx)
	if err != nil {
		return cursorUnavailable
	}
	for _, m := range mons {
		if m.Focused {
			packed := (uint64(uint32(int32(m.X))) << 32) | uint64(uint32(int32(m.Y)))
			return C.longlong(int64(packed))
		}
	}
	if w, werr := c.ActiveWindow(ctx); werr == nil && w.Size[0] > 0 && w.Size[1] > 0 {
		cx, cy := w.At[0]+w.Size[0]/2, w.At[1]+w.Size[1]/2
		for _, m := range mons {
			if cx >= m.X && cx < m.X+m.Width && cy >= m.Y && cy < m.Y+m.Height {
				packed := (uint64(uint32(int32(m.X))) << 32) | uint64(uint32(int32(m.Y)))
				return C.longlong(int64(packed))
			}
		}
	}
	return cursorUnavailable
}

//export goBarUISavePosition
func goBarUISavePosition(x, y C.int) {
	if err := bar.SavePosition(bar.Position{X: int(x), Y: int(y)}); err != nil {
		bar.Logf("bar position save failed: %v", err)
	}
}

//export goBarUIHover
func goBarUIHover() {
	class, addr, ok := focusedWindow()
	if !ok || addr == "" || isBarClass(class) {
		return
	}
	barHyprMu.Lock()
	lastFocus = addr
	barHyprMu.Unlock()
}

func recordDragFocus() {
	class, addr, ok := focusedWindow()
	if ok && addr != "" && !isBarClass(class) {
		barHyprMu.Lock()
		lastFocus = addr
		dragFocus = addr
		dragDone = false
		barHyprMu.Unlock()
		return
	}
	barHyprMu.Lock()
	if lastFocus != "" {
		dragFocus = lastFocus
	}
	dragDone = false
	barHyprMu.Unlock()
}

func applyBarNoFocus(enabled bool) error {
	c := hyprClient()
	if c == nil {
		return nil
	}
	ctx, cancel := hyprContext()
	defer cancel()
	barHyprMu.Lock()
	addr := barWinAddr
	barHyprMu.Unlock()
	if addr == "" {
		found, err := findBarWindow(ctx, c)
		if err != nil {
			return err
		}
		addr = found
	}
	return c.SetWindowNoFocus(ctx, addr, enabled)
}

// goBarUINativeDragStart records the destination window and marks the bar
// no_focus before the native move request. Hyprland then cannot steal focus
// when the move starts or ends while the pointer is held.
//
//export goBarUINativeDragStart
func goBarUINativeDragStart() {
	recordDragFocus()
	if err := applyBarNoFocus(true); err != nil {
		bar.Logf("drag no_focus set: %v", err)
		return
	}
	barHyprMu.Lock()
	dragNoFocus = true
	barHyprMu.Unlock()
	bar.Logf("drag no_focus set")
}

//export goBarUINativeDragUnlock
func goBarUINativeDragUnlock() {
	barHyprMu.Lock()
	had := dragNoFocus
	dragNoFocus = false
	barHyprMu.Unlock()
	if !had {
		return
	}
	if err := applyBarNoFocus(false); err != nil {
		bar.Logf("drag no_focus clear: %v", err)
		return
	}
	bar.Logf("drag no_focus clear")
}

//export goBarUIDragStart
func goBarUIDragStart() {
	recordDragFocus()
}

// goBarUIDragEnd restores keyboard focus if a drag left it on the bar. It
// only runs when the bar is actually active, so a normal drag end that
// Hyprland left on the destination window is a no-op.
//
//export goBarUIDragEnd
func goBarUIDragEnd() {
	barHyprMu.Lock()
	if dragDone {
		barHyprMu.Unlock()
		return
	}
	target := dragFocus
	if target == "" {
		target = lastFocus
	}
	barHyprMu.Unlock()
	if target == "" {
		return
	}
	class, addr, ok := focusedWindow()
	if !ok || addr == "" || !isBarClass(class) {
		return
	}
	barHyprMu.Lock()
	dragDone = true
	barHyprMu.Unlock()
	bar.Logf("drag focus restore -> %s", target)
	focusWindow(target)
}

//export goBarUINativeDragLog
func goBarUINativeDragLog(stage, x, y C.int) {
	switch int(stage) {
	case 0:
		bar.Logf("drag native: press")
	case 1:
		bar.Logf("drag native: pos %d,%d", int(x), int(y))
	case 2:
		bar.Logf("drag native: settled %d,%d", int(x), int(y))
	case 3:
		bar.Logf("drag native: end %d,%d", int(x), int(y))
	}
}
