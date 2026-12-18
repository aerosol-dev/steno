//go:build linux && !nolayershell

// Layer-shell binding: turns the steno-live window into a Wayland layer
// surface BEFORE it is mapped.
//
// Why: Wayland forbids client-side geometry on normal windows - GTK3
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

// The steno-live window, cached when found (even when layer-shell init
// is skipped) - geometry dispatch needs it on the main thread.
GtkWindow *g_steno_window = NULL;

// resize_trampoline runs on the glib main loop (via g_idle_add): GTK
// geometry calls from other threads are silently LOST on X11 (wails has
// no main-thread dispatch for SetSize/SetPosition).
gboolean resize_trampoline(gpointer data) {
    int *dims = (int *)data;
    if (g_steno_window != NULL) {
        gtk_window_resize(g_steno_window, (gint)dims[0], (gint)dims[1]);
        gtk_window_move(g_steno_window, (gint)dims[2], (gint)dims[3]);
    }
    free(dims);
    return FALSE; // one-shot
}
*/
import "C"

import (
	"strings"
	"sync"
	"unsafe"
)

var layerLogOnce sync.Once

var layerActive bool

// initLayerShell finds the steno-live GTK window among toplevels and
// converts it to a layer surface. Must run BEFORE the window is mapped.
// Returns false when the window isn't found yet or layer-shell is
// unavailable (X11 / no compositor support) - the caller then shows a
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
		realized := C.gtk_widget_get_realized(widget)
		C.g_steno_window = win // cache for main-thread geometry dispatch
		if realized != 0 {
			// first realized attempt happens AFTER wails has mapped the
			// window; log it once, not on every retry tick
			layerLogOnce.Do(func() {
				liveLog("layer init: window already realized - layer shell unavailable via wails, plain window")
			})
			// gtk_layer_init_for_window on a REALIZED window silently
			// breaks mapping (Wails realizes during startup, before
			// OnStartup - the layer path needs pre-realize init, which
			// requires a wails patch or a standalone GTK overlay app).
			// Plain window until then.
			return false
		}
		// gtk_layer_init_for_window returns void - Wayland-only library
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

// layerResize resizes AND re-positions the bar, dispatched through the
// glib main loop. GTK geometry calls from other threads are silently
// lost on X11 (wails has no main-thread dispatch for SetSize /
// SetPosition) - this was the invisible expand button. Works for layer
// surfaces (client-sized) and X11/XWayland windows (X11 honors client
// geometry; only native Wayland toplevels refuse it).
func layerResize(width, height, x, y int) bool {
	if C.g_steno_window == nil {
		return false
	}
	dims := (*C.int)(C.malloc(4 * C.sizeof_int))
	slice := (*[4]C.int)(unsafe.Pointer(dims))
	slice[0] = C.int(width)
	slice[1] = C.int(height)
	slice[2] = C.int(x)
	slice[3] = C.int(y)
	C.g_idle_add_full(C.G_PRIORITY_DEFAULT_IDLE, C.GSourceFunc(C.resize_trampoline),
		C.gpointer(unsafe.Pointer(dims)), nil)
	return true
}
