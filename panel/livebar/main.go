//go:build linux

// Standalone GTK3 layer-shell dictation bar.
//
// This is the native replacement UI for the Wails/webview dictation bar,
// built on bar.Controller. It uses gtk-layer-shell on Hyprland/wlroots and
// falls back to a plain GTK window on X11 or non-layer-shell Wayland.
package main

/*
#cgo pkg-config: gtk+-3.0 gtk-layer-shell-0
#include <stdlib.h>
#include "barui.h"
*/
import "C"

import (
	"flag"
	"fmt"
	"os"
	"time"
	"unsafe"

	"steno/config"
	"steno/notify"
	"steno/panel/bar"
	"steno/paste"
)

type gtkUI struct{}

func (u *gtkUI) Emit(event string, payload any) {
	switch event {
	case "state":
		if m, ok := payload.(map[string]string); ok {
			postPhase(m["phase"])
		}
	case "live":
		switch v := payload.(type) {
		case string:
			postSnapshot(v)
		case map[string]string:
			postSnapshotParts(v["confirmed"], v["partial"])
		}
	case "level":
		switch v := payload.(type) {
		case float64:
			C.barui_post_level(C.double(v))
		case float32:
			C.barui_post_level(C.double(v))
		case int:
			C.barui_post_level(C.double(v))
		}
	case "elapsed":
		switch v := payload.(type) {
		case int:
			C.barui_post_elapsed(C.int(v))
		case float64:
			C.barui_post_elapsed(C.int(v))
		}
	case "done":
		text, errText := "", ""
		if m, ok := payload.(map[string]string); ok {
			text, errText = m["text"], m["error"]
		}
		postDone(text, errText)
	case "final":
		if m, ok := payload.(map[string]any); ok {
			if text, ok := m["text"].(string); ok {
				postFinal(text)
			}
		}
	}
}

func postString(fn func(*C.char), s string) {
	p := C.CString(s)
	defer C.free(unsafe.Pointer(p))
	fn(p)
}

func postPhase(phase string) {
	postString(func(p *C.char) { C.barui_post_phase(p) }, phase)
}
func postSnapshot(text string) {
	postString(func(p *C.char) { C.barui_post_snapshot(p) }, text)
}
func postSnapshotParts(confirmed, partial string) {
	cc := C.CString(confirmed)
	defer C.free(unsafe.Pointer(cc))
	cp := C.CString(partial)
	defer C.free(unsafe.Pointer(cp))
	C.barui_post_snapshot_parts(cc, cp)
}
func postFinal(text string) {
	postString(func(p *C.char) { C.barui_post_final(p) }, text)
}
func postDone(text, errText string) {
	ct := C.CString(text)
	defer C.free(unsafe.Pointer(ct))
	ce := C.CString(errText)
	defer C.free(unsafe.Pointer(ce))
	C.barui_post_done(ct, ce)
}

func (u *gtkUI) Show() { C.barui_show() }
func (u *gtkUI) Hide() { C.barui_hide() }
func (u *gtkUI) ResizeBar(int) {
	// The native bar computes its own height from wrapped text up to the
	// capped maximum; the resize diagnostic command is a no-op here.
}
func (u *gtkUI) ClipboardGet() (string, error) {
	p := C.barui_clipboard_get()
	if p == nil {
		return "", nil
	}
	defer C.barui_free(unsafe.Pointer(p))
	return C.GoString(p), nil
}
func (u *gtkUI) ClipboardSet(text string) error {
	p := C.CString(text)
	defer C.free(unsafe.Pointer(p))
	C.barui_clipboard_set(p)
	return nil
}
func (u *gtkUI) FocusedWindow() (string, string, error) {
	return paste.FocusedWindow()
}
func (u *gtkUI) FocusWindow(addr string) error {
	return paste.FocusWindow(addr)
}
func (u *gtkUI) NotifyError(msg string) {
	n, err := notify.Send(notify.Options{Title: "steno", Body: msg})
	if err != nil {
		return
	}
	go func() {
		time.Sleep(3 * time.Second)
		_ = n.Close()
	}()
}
func (u *gtkUI) ResetBarPosition() { C.barui_reset_position() }
func (u *gtkUI) SetTheme(theme string) {
	postString(func(p *C.char) { C.barui_post_theme(p) }, theme)
}
func (u *gtkUI) Exit() { C.barui_exit() }

func main() {
	modeName := flag.String("mode", "auto", "auto, layer or plain")
	preview := flag.Bool("preview", false, "replay a scripted session for design review")
	device := flag.String("device", "", "capture target (empty = default mic)")
	model := flag.String("model", "", "parakeet model path override")
	language := flag.String("language", "", "transcription language override")
	flag.Parse()

	mode := 0
	switch *modeName {
	case "auto":
		mode = 0
	case "layer":
		mode = 1
	case "plain":
		mode = 2
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q (want auto, layer or plain)\n", *modeName)
		os.Exit(2)
	}
	posX, posY, hasPos := 0, 0, 0
	if pos, ok := bar.LoadPosition(); ok {
		posX, posY, hasPos = pos.X, pos.Y, 1
	}
	theme := config.ThemeSystem
	if cfg, err := config.Load(""); err == nil && cfg.UI.Theme != "" {
		theme = cfg.UI.Theme
	}
	ctheme := C.CString(theme)
	if code := int(C.barui_init(C.int(mode), C.int(posX), C.int(posY), C.int(hasPos), ctheme)); code != 0 {
		C.free(unsafe.Pointer(ctheme))
		os.Exit(code)
	}
	C.free(unsafe.Pointer(ctheme))

	ui := &gtkUI{}
	ctl := bar.New(bar.Options{
		Preview:   *preview,
		Device:    *device,
		ModelPath: *model,
		Language:  *language,
	}, ui)
	appController = ctl

	if *preview {
		go func() {
			time.Sleep(900 * time.Millisecond)
			ui.Show()
			time.Sleep(160 * time.Millisecond)
			ctl.Preview()
		}()
	} else {
		ctl.Start()
	}

	startFocusTracker()
	C.barui_run()
	ctl.Shutdown()
}
