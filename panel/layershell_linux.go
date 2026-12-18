//go:build linux

// Layer-shell binding: turns the steno-live window into a Wayland layer
// surface BEFORE it is mapped.
//
// Why: Wayland forbids client-side geometry on normal windows — GTK3
// ignores gtk_window_resize/position for mapped toplevels, so the bar
// could neither move to top-center nor grow downward. A layer surface is
// CLIENT-SIZED (growth = just commit a taller buffer), sits on the
// OVERLAY layer above all windows, and with keyboard-mode NONE never
// takes focus (the focus hand-back disappears entirely).
//
// Anchor TOP only: horizontal position defaults to centered, so the pill
// sits top-center with its natural (resizable) width.
//
// Build: #cgo pkg-config gtk-layer-shell-0.1 (extra/gtk-layer-shell).
package main

/*
#cgo pkg-config: gtk-layer-shell-0
#include <gtk-layer-shell.h>
#include <gtk/gtk.h>

// The steno-live window, cached at init for later resize calls.
GtkWindow *g_steno_window = NULL;
*/
import "C"

import (
	"strings"
	"unsafe"
)

var layerActive bool

// initLayerShell finds the steno-live GTK window among toplevels and
// converts it to a layer surface. Must run BEFORE the window is mapped.
// Returns false when the window isn't found yet or layer-shell is
// unavailable (X11 / no compositor support) — the caller then shows a
// plain window.
func initLayerShell() bool {
	list := C.gtk_window_list_toplevels()
	if list == nil {
		return false
	}
	defer C.g_list_free(list)

	for l := list; l != nil; l = (*C.GList)(unsafe.Pointer(l)).next {
		widget := (*C.GtkWidget)(unsafe.Pointer((*C.GList)(unsafe.Pointer(l)).data))
		if widget == nil {
			continue
		}
		win := (*C.GtkWindow)(unsafe.Pointer(widget))
		title := C.gtk_window_get_title(win)
		if title == nil || !strings.Contains(C.GoString(title), "steno-live") {
			continue
		}
		// gtk_layer_init_for_window returns void — Wayland-only library
		// (the caller gates on the session type; on X11 it must not be
		// called at all). Mapping failures surface as no-window on map.
		C.gtk_layer_init_for_window(win)
		C.gtk_layer_set_layer(win, C.GTK_LAYER_SHELL_LAYER_OVERLAY)
		C.gtk_layer_set_keyboard_mode(win, C.GTK_LAYER_SHELL_KEYBOARD_MODE_NONE)
		C.gtk_layer_set_anchor(win, C.GTK_LAYER_SHELL_EDGE_TOP, C.TRUE)
		C.gtk_layer_set_margin(win, C.GTK_LAYER_SHELL_EDGE_TOP, 10)
		C.gtk_layer_set_exclusive_zone(win, 0)
		C.gtk_layer_set_namespace(win, C.CString("steno"))
		C.g_steno_window = win
		layerActive = true
		return true
	}
	return false
}

// layerResize sizes the layer surface. Clients own their geometry on
// layer surfaces — this WORKS on Wayland (unlike gtk_window_resize on
// mapped toplevels, which the compositor ignores).
func layerResize(width, height int) bool {
	if !layerActive || C.g_steno_window == nil {
		return false
	}
	C.gtk_window_resize(C.g_steno_window, C.gint(width), C.gint(height))
	return true
}
