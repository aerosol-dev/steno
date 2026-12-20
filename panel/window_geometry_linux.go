//go:build linux

// Plain-window geometry dispatch for the resident dictation bar.
//
// Wayland forbids client-side positioning of normal toplevels, so the bar
// relies on Hyprland window rules there. X11 and plain GTK geometry still
// use these helpers; GTK calls are queued on the glib main loop because
// calling them from a session goroutine is unreliable.
package main

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>
#include <string.h>
#include <stdlib.h>

// The steno-live GTK window, cached when located.
static GtkWindow *g_steno_window = NULL;

gboolean resize_trampoline(gpointer data)
{
    int *dims = (int *)data;
    if (g_steno_window != NULL) {
        gtk_window_resize(g_steno_window, (gint)dims[0], (gint)dims[1]);
        gtk_window_move(g_steno_window, (gint)dims[2], (gint)dims[3]);
    }
    free(dims);
    return FALSE;
}

static gboolean locate_bar_window_c(void)
{
    GList *list = gtk_window_list_toplevels();
    if (list == NULL) {
        return FALSE;
    }
    for (GList *l = list; l != NULL; l = l->next) {
        GtkWidget *widget = (GtkWidget *)l->data;
        if (widget == NULL) {
            continue;
        }
        GtkWindow *win = GTK_WINDOW(widget);
        const gchar *title = gtk_window_get_title(win);
        if (title != NULL && strstr(title, "steno-live") != NULL) {
            g_steno_window = win;
            // Ask the desktop not to focus the bar when it maps. Hyprland
            // uses its no_focus rule; this covers X11 and other Wayland
            // compositors that honor GTK focus hints.
            gtk_window_set_accept_focus(win, FALSE);
            gtk_window_set_focus_on_map(win, FALSE);
            g_list_free(list);
            return TRUE;
        }
    }
    g_list_free(list);
    return FALSE;
}

static int queue_resize_bar(int width, int height, int x, int y)
{
    if (g_steno_window == NULL) {
        return 0;
    }
    int *dims = (int *)g_malloc(4 * sizeof(int));
    dims[0] = width;
    dims[1] = height;
    dims[2] = x;
    dims[3] = y;
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, resize_trampoline, dims, NULL);
    return 1;
}
*/
import "C"

// locateBarWindow caches the steno-live GTK window for later geometry
// calls. Called once at startup after Wails realizes the window.
func locateBarWindow() bool { return C.locate_bar_window_c() != C.TRUE }

// resizeBarWindow resizes and repositions the bar through the glib main
// loop. Returns false when the window has not been located.
func resizeBarWindow(width, height, x, y int) bool {
	return C.queue_resize_bar(C.int(width), C.int(height), C.int(x), C.int(y)) != 0
}
