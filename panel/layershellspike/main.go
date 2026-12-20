//go:build linux

// Standalone GTK3 layer-shell spike for the dictation bar.
//
// This is a de-risking prototype for #37 / #9: no Wails, no WebKit, just a
// GTK3 window with gtk-layer-shell. It verifies namespace, overlay layer,
// top anchor, keyboard NONE, focus behavior and client-driven height
// changes before the real bar UI and controller extraction land.
package main

/*
#cgo pkg-config: gtk+-3.0 gtk-layer-shell-0
#include <gtk/gtk.h>
#include <gtk-layer-shell.h>
#include <stdio.h>
#include <stdlib.h>

static GtkWidget *g_window = NULL;
static GtkWidget *g_label = NULL;
static GtkWidget *g_toggle = NULL;
static int g_expanded = 0;

static void toggle_cb(GtkButton *button, gpointer data) {
    (void)button;
    (void)data;
    g_expanded = !g_expanded;
    if (g_expanded) {
        gtk_label_set_text(GTK_LABEL(g_label),
            "steno layer-shell spike\nsecond line proves client-driven height growth");
        gtk_button_set_label(GTK_BUTTON(g_toggle), "Shrink");
        gtk_widget_set_size_request(GTK_WIDGET(g_window), 460, 150);
        gtk_window_resize(GTK_WINDOW(g_window), 460, 150);
    } else {
        gtk_label_set_text(GTK_LABEL(g_label), "steno layer-shell spike");
        gtk_button_set_label(GTK_BUTTON(g_toggle), "Grow");
        gtk_widget_set_size_request(GTK_WIDGET(g_window), 460, 54);
        gtk_window_resize(GTK_WINDOW(g_window), 460, 54);
    }
    gtk_widget_queue_resize(GTK_WIDGET(g_window));
}

static void close_cb(GtkButton *button, gpointer data) {
    (void)button;
    (void)data;
    gtk_main_quit();
}

static gboolean quit_timeout(gpointer data) {
    (void)data;
    gtk_main_quit();
    return G_SOURCE_REMOVE;
}

static gboolean map_cb(GtkWidget *widget, GdkEvent *event, gpointer data) {
    (void)event;
    (void)data;
    GtkWindow *win = GTK_WINDOW(widget);
    if (gtk_layer_is_layer_window(win)) {
        printf("mapped: layer=%d namespace=%s keyboard=%d protocol=%u\n",
            (int)gtk_layer_get_layer(win),
            gtk_layer_get_namespace(win),
            (int)gtk_layer_get_keyboard_mode(win),
            gtk_layer_get_protocol_version());
    } else {
        printf("mapped: plain fallback\n");
    }
    fflush(stdout);
    return FALSE;
}

static void add_css(void) {
    GtkCssProvider *css = gtk_css_provider_new();
    const char *style =
        "window { background-color: #0d0f13; color: #e8e9ee; font-family: sans-serif; }\n"
        ".bar { background-color: #14171c; border: 1px solid rgba(255,255,255,0.10); border-radius: 14px; padding: 10px 14px; }\n"
        ".title { color: #e8e9ee; font-size: 13px; font-weight: 600; }\n"
        "button { background-color: #191d23; color: #cfd5dc; border: 1px solid rgba(255,255,255,0.10); border-radius: 8px; padding: 4px 10px; font-size: 12px; }\n"
        "button:hover { color: #ffffff; border-color: rgba(255,255,255,0.25); }\n";
    gtk_css_provider_load_from_data(css, style, -1, NULL);
    gtk_style_context_add_provider_for_screen(gdk_screen_get_default(),
        GTK_STYLE_PROVIDER(css), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
    g_object_unref(css);
}

static int run_spike(int mode, int exit_after_ms) {
    if (!gtk_init_check(NULL, NULL)) {
        fprintf(stderr, "gtk_init_check failed (no display?)\n");
        return 2;
    }
    int supported = gtk_layer_is_supported() ? 1 : 0;
    int use_layer = 0;
    if (mode == 1) {
        if (!supported) {
            fprintf(stderr, "layer-shell requested but this display does not support zwlr_layer_shell_v1\n");
            return 2;
        }
        use_layer = 1;
    } else if (mode == 0) {
        use_layer = supported;
    }
    printf("starting: mode=%s supported=%d protocol=%u\n",
        use_layer ? "layer" : "plain", supported,
        supported ? gtk_layer_get_protocol_version() : 0);
    fflush(stdout);

    add_css();
    GtkWidget *window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    g_window = window;
    gtk_window_set_title(GTK_WINDOW(window), "steno-layershell-spike");
    gtk_window_set_default_size(GTK_WINDOW(window), 460, 54);
    gtk_window_set_decorated(GTK_WINDOW(window), FALSE);
    gtk_window_set_accept_focus(GTK_WINDOW(window), FALSE);
    gtk_window_set_focus_on_map(GTK_WINDOW(window), FALSE);
    gtk_window_set_keep_above(GTK_WINDOW(window), TRUE);

    if (use_layer) {
        gtk_layer_init_for_window(GTK_WINDOW(window));
        gtk_layer_set_namespace(GTK_WINDOW(window), "steno");
        gtk_layer_set_layer(GTK_WINDOW(window), GTK_LAYER_SHELL_LAYER_OVERLAY);
        gtk_layer_set_anchor(GTK_WINDOW(window), GTK_LAYER_SHELL_EDGE_TOP, TRUE);
        gtk_layer_set_margin(GTK_WINDOW(window), GTK_LAYER_SHELL_EDGE_TOP, 10);
        gtk_layer_set_keyboard_mode(GTK_WINDOW(window), GTK_LAYER_SHELL_KEYBOARD_MODE_NONE);
        gtk_layer_set_exclusive_zone(GTK_WINDOW(window), 0);
    }

    GtkWidget *bar = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 10);
    gtk_style_context_add_class(gtk_widget_get_style_context(bar), "bar");
    g_label = gtk_label_new("steno layer-shell spike");
    gtk_style_context_add_class(gtk_widget_get_style_context(g_label), "title");
    gtk_label_set_xalign(GTK_LABEL(g_label), 0.0f);
    gtk_widget_set_hexpand(g_label, TRUE);
    g_toggle = gtk_button_new_with_label("Grow");
    GtkWidget *close = gtk_button_new_with_label("Close");
    gtk_box_pack_start(GTK_BOX(bar), g_label, TRUE, TRUE, 0);
    gtk_box_pack_end(GTK_BOX(bar), close, FALSE, FALSE, 0);
    gtk_box_pack_end(GTK_BOX(bar), g_toggle, FALSE, FALSE, 0);
    gtk_container_add(GTK_CONTAINER(window), bar);

    g_signal_connect(window, "destroy", G_CALLBACK(gtk_main_quit), NULL);
    g_signal_connect(window, "map-event", G_CALLBACK(map_cb), NULL);
    g_signal_connect(g_toggle, "clicked", G_CALLBACK(toggle_cb), NULL);
    g_signal_connect(close, "clicked", G_CALLBACK(close_cb), NULL);

    gtk_widget_show_all(window);
    if (use_layer) {
        // Force the compositor to apply the requested surface size.
        gtk_window_resize(GTK_WINDOW(window), 460, 54);
    }
    if (exit_after_ms > 0) {
        g_timeout_add((guint)exit_after_ms, quit_timeout, NULL);
    }
    gtk_main();
    return 0;
}
*/
import "C"

import (
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	modeName := flag.String("mode", "auto", "auto, layer or plain")
	exitAfter := flag.Duration("exit-after", 0, "auto-close after duration (for smoke tests)")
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
	ms := 0
	if *exitAfter > 0 {
		ms = int(*exitAfter / time.Millisecond)
	}
	if code := int(C.run_spike(C.int(mode), C.int(ms))); code != 0 {
		os.Exit(code)
	}
}
