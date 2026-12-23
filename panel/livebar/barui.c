#include "barui.h"

#include <gtk/gtk.h>
#include <gtk-layer-shell.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

extern void goBarUIQuit(void);
extern long long goBarUICursorPos(void);
extern long long goBarUIPlainPosition(void);
extern long long goBarUIFocusOrigin(void);
extern void goBarUINativeDragLog(int stage, int x, int y);
extern int goBarUIMovePlain(int x, int y);
extern void goBarUISavePosition(int x, int y);
extern void goBarUIHover(void);
extern void goBarUIDragStart(void);
extern void goBarUIDragEnd(void);
extern void goBarUINativeDragStart(void);
extern void goBarUINativeDragUnlock(void);

enum {
    BAR_WIDTH = 460,
    BAR_MIN_HEIGHT = 54,
    BAR_MAX_HEIGHT = 280,
    BAR_TOP_ROW = 52,
    BAR_TEXT_WIDTH = 428,
    BAR_TOP_MARGIN = 100,
};

enum {
    PHASE_IDLE = 0,
    PHASE_LOADING,
    PHASE_RECORDING,
    PHASE_FINISHING,
    PHASE_CLEANING,
    PHASE_DONE,
    PHASE_ERROR,
};

enum {
    POST_PHASE = 1,
    POST_SNAPSHOT,
    POST_SNAPSHOT_PARTS,
    POST_DONE,
    POST_FINAL,
    POST_LEVEL,
    POST_ELAPSED,
    POST_THEME,
};

typedef struct {
    int kind;
    char *text;
    char *err;
    double value;
    int ivalue;
} Post;

static GtkWidget *g_window = NULL;
static GtkWidget *g_root = NULL;
static GtkWidget *g_toprow = NULL;
static GtkWidget *g_drag_handle = NULL;
static GtkWidget *g_pie = NULL;
static GtkWidget *g_dot = NULL;
static GtkWidget *g_phase_label = NULL;
static GtkWidget *g_wave = NULL;
static GtkWidget *g_timer = NULL;
static GtkWidget *g_scroll = NULL;
static GtkWidget *g_text = NULL;
static GtkWidget *g_placeholder = NULL;
static GtkTextBuffer *g_buffer = NULL;
static GtkTextTag *g_tag_confirmed = NULL;
static GtkTextTag *g_tag_tail = NULL;
static GtkTextTag *g_tag_new = NULL;
static GtkTextTag *g_tag_error = NULL;

static int g_phase = PHASE_IDLE;
static int g_use_layer = 0;
static int g_height = BAR_MIN_HEIGHT;
static int g_bar_x = 0;
static int g_bar_y = BAR_TOP_MARGIN;
static int g_monitor_index = 0;
static int g_layer_monitor_index = -1;
static int g_dragging = 0;
static int g_drag_dirty = 0;
static int g_drag_grab_active = 0;
static guint g_drag_tick_id = 0;
static int g_drag_offset_x = 0;
static int g_drag_offset_y = 0;
static int g_native_drag = 0;
static guint g_native_poll_id = 0;
static int g_native_stable = 0;
static int g_native_last_x = 0;
static int g_native_last_y = 0;
static int g_native_pos_known = 0;
static int g_native_saved = 0;
static int g_native_unlocked = 0;
static int g_elapsed = 0;
static double g_level = 0.0;
static double g_bars[8];
static double g_targets[8];
static char *g_current_text = NULL;
static char **g_old_words = NULL;
static int g_old_word_count = 0;
static guint g_tick_id = 0;
static gint64 g_phase_started = 0;
static double g_pie_angle = 0;
static int g_phase_shown_sec = -1;
static int g_theme = 0; /* 0 system, 1 dark, 2 light */
static int g_light = 0;
static GtkCssProvider *g_css = NULL;

static const char *PHASE_LABELS[] = {
    "Ready", "Loading", "Listening", "Transcribing", "Cleaning", "Saved", "Error",
};

static int parse_theme(const char *theme);
static int resolve_light_theme(void);
static void apply_css(void);
static void update_text_tag_colors(void);
static void update_placeholder(void);
static void update_height(void);
static void apply_bar_position(void);
static void finish_drag(void);
static void stop_native_drag(int save);

#define CURSOR_UNAVAILABLE (-9223372036854775807LL - 1)

static int cursor_packed(double *x, double *y) {
    long long packed = goBarUICursorPos();
    if (packed == CURSOR_UNAVAILABLE) return 0;
    uint64_t u = (uint64_t)packed;
    int32_t ix = (int32_t)(u >> 32);
    int32_t iy = (int32_t)(u & 0xffffffffULL);
    *x = (double)ix;
    *y = (double)iy;
    return 1;
}

static int event_pointer_global(GdkEvent *event, double *x, double *y) {
    if (cursor_packed(x, y)) return 1;
    if (event && gdk_event_get_root_coords(event, x, y) && isfinite(*x) && isfinite(*y)) return 1;
    return 0;
}

static int current_pointer_global(double *x, double *y) {
    if (cursor_packed(x, y)) return 1;
    GdkDisplay *display = gdk_display_get_default();
    if (!display) return 0;
    GdkSeat *seat = gdk_display_get_default_seat(display);
    GdkDevice *pointer = seat ? gdk_seat_get_pointer(seat) : NULL;
    if (!pointer) return 0;
    int gx = 0, gy = 0;
    gdk_device_get_position(pointer, NULL, &gx, &gy);
    *x = gx;
    *y = gy;
    return 1;
}

static int using_x11_display(void) {
    const char *backend = g_getenv("GDK_BACKEND");
    if (backend && g_ascii_strcasecmp(backend, "x11") == 0) return 1;
    const char *wayland = g_getenv("WAYLAND_DISPLAY");
    return !(wayland && *wayland);
}

static int plain_window_position(int *x, int *y) {
    long long packed = goBarUIPlainPosition();
    if (packed != CURSOR_UNAVAILABLE) {
        uint64_t u = (uint64_t)packed;
        *x = (int32_t)(u >> 32);
        *y = (int32_t)(u & 0xffffffffULL);
        return 1;
    }
    if (!g_window || !using_x11_display()) return 0;
    int gx = 0, gy = 0;
    gtk_window_get_position(GTK_WINDOW(g_window), &gx, &gy);
    *x = gx;
    *y = gy;
    return 1;
}

static int monitor_count(void) {
    GdkDisplay *display = gdk_display_get_default();
    if (!display) return 1;
    int n = gdk_display_get_n_monitors(display);
    return n > 0 ? n : 1;
}

static void monitor_geometry(int idx, GdkRectangle *out) {
    memset(out, 0, sizeof(*out));
    out->width = 1920;
    out->height = 1080;
    GdkDisplay *display = gdk_display_get_default();
    if (!display) return;
    int n = gdk_display_get_n_monitors(display);
    if (n <= 0) return;
    if (idx < 0 || idx >= n) idx = 0;
    GdkMonitor *mon = gdk_display_get_monitor(display, idx);
    if (!mon) return;
    gdk_monitor_get_geometry(mon, out);
    if (out->width <= 0 || out->height <= 0) {
        out->width = 1920;
        out->height = 1080;
    }
}

static int focus_origin_packed(int *x, int *y) {
    long long packed = goBarUIFocusOrigin();
    if (packed == CURSOR_UNAVAILABLE) return 0;
    uint64_t u = (uint64_t)packed;
    int32_t ix = (int32_t)(u >> 32);
    int32_t iy = (int32_t)(u & 0xffffffffULL);
    *x = (int)ix;
    *y = (int)iy;
    return 1;
}

static int focused_monitor_index(void) {
    int fx = 0, fy = 0;
    if (!focus_origin_packed(&fx, &fy)) return -1;
    int n = monitor_count();
    for (int i = 0; i < n; i++) {
        GdkRectangle r;
        monitor_geometry(i, &r);
        if (r.x == fx && r.y == fy) return i;
    }
    return -1;
}

static int monitor_containing(int x, int y) {
    int n = monitor_count();
    for (int i = 0; i < n; i++) {
        GdkRectangle r;
        monitor_geometry(i, &r);
        if (x >= r.x && x < r.x + r.width && y >= r.y && y < r.y + r.height) return i;
    }
    return -1;
}

static int monitor_nearest(int x, int y) {
    int n = monitor_count();
    int best = 0;
    long long best_d = -1;
    for (int i = 0; i < n; i++) {
        GdkRectangle r;
        monitor_geometry(i, &r);
        long long dx = 0, dy = 0;
        if (x < r.x) dx = r.x - x;
        else if (x >= r.x + r.width) dx = x - (r.x + r.width - 1);
        if (y < r.y) dy = r.y - y;
        else if (y >= r.y + r.height) dy = y - (r.y + r.height - 1);
        long long d = dx * dx + dy * dy;
        if (best_d < 0 || d < best_d) {
            best_d = d;
            best = i;
        }
    }
    return best;
}

static int default_monitor_index(void) {
    int focused = focused_monitor_index();
    if (focused >= 0) return focused;
    double px = 0, py = 0;
    if (cursor_packed(&px, &py)) {
        int idx = monitor_containing((int)llround(px), (int)llround(py));
        if (idx >= 0) return idx;
    }
    GdkDisplay *display = gdk_display_get_default();
    if (display) {
        GdkSeat *seat = gdk_display_get_default_seat(display);
        GdkDevice *pointer = seat ? gdk_seat_get_pointer(seat) : NULL;
        if (pointer) {
            int gx = 0, gy = 0;
            gdk_device_get_position(pointer, NULL, &gx, &gy);
            int idx = monitor_containing(gx, gy);
            if (idx >= 0) return idx;
        }
        GdkMonitor *primary = gdk_display_get_primary_monitor(display);
        if (primary) {
            int n = gdk_display_get_n_monitors(display);
            for (int i = 0; i < n; i++) {
                if (gdk_display_get_monitor(display, i) == primary) return i;
            }
        }
    }
    return 0;
}

static void ensure_monitor_index(void) {
    int n = monitor_count();
    if (g_monitor_index < 0 || g_monitor_index >= n) g_monitor_index = default_monitor_index();
}

static int bar_height_for_clamp(void) {
    int h = g_height;
    if (h < BAR_MIN_HEIGHT) h = BAR_MIN_HEIGHT;
    return h;
}

static void clamp_bar_position(void) {
    ensure_monitor_index();
    GdkRectangle r;
    monitor_geometry(g_monitor_index, &r);
    int max_x = r.x + r.width - BAR_WIDTH;
    int max_y = r.y + r.height - bar_height_for_clamp();
    if (max_x < r.x) max_x = r.x;
    if (max_y < r.y) max_y = r.y;
    if (g_bar_x < r.x) g_bar_x = r.x;
    if (g_bar_x > max_x) g_bar_x = max_x;
    if (g_bar_y < r.y) g_bar_y = r.y;
    if (g_bar_y > max_y) g_bar_y = max_y;
}

static void default_bar_position(int idx) {
    int n = monitor_count();
    if (idx < 0 || idx >= n) idx = default_monitor_index();
    g_monitor_index = idx;
    GdkRectangle r;
    monitor_geometry(idx, &r);
    g_bar_x = r.x + (r.width - BAR_WIDTH) / 2;
    if (g_bar_x < r.x) g_bar_x = r.x;
    g_bar_y = r.y + BAR_TOP_MARGIN;
    clamp_bar_position();
}

static void init_bar_position(int has_pos, int sx, int sy) {
    g_height = BAR_MIN_HEIGHT;
    int def = default_monitor_index();
    if (!has_pos) {
        default_bar_position(def);
        return;
    }
    int idx = monitor_containing(sx, sy);
    if (idx < 0 || idx != def) {
        /* Saved position is on another monitor or the layout changed. */
        default_bar_position(def);
        return;
    }
    g_monitor_index = idx;
    g_bar_x = sx;
    g_bar_y = sy;
    clamp_bar_position();
}

static void sync_focus_monitor(void) {
    int idx = focused_monitor_index();
    if (idx < 0 || idx == g_monitor_index) return;
    default_bar_position(idx);
}

static void apply_bar_position(void) {
    if (!g_window || g_native_drag) return;
    clamp_bar_position();
    if (g_use_layer) {
        GdkDisplay *display = gdk_display_get_default();
        GdkMonitor *mon = display ? gdk_display_get_monitor(display, g_monitor_index) : NULL;
        if (mon && g_layer_monitor_index != g_monitor_index) {
            gtk_layer_set_monitor(GTK_WINDOW(g_window), mon);
            g_layer_monitor_index = g_monitor_index;
        }
        GdkRectangle r;
        monitor_geometry(g_monitor_index, &r);
        gtk_layer_set_anchor(GTK_WINDOW(g_window), GTK_LAYER_SHELL_EDGE_TOP, TRUE);
        gtk_layer_set_anchor(GTK_WINDOW(g_window), GTK_LAYER_SHELL_EDGE_LEFT, TRUE);
        gtk_layer_set_anchor(GTK_WINDOW(g_window), GTK_LAYER_SHELL_EDGE_RIGHT, FALSE);
        gtk_layer_set_anchor(GTK_WINDOW(g_window), GTK_LAYER_SHELL_EDGE_BOTTOM, FALSE);
        int left = g_bar_x - r.x;
        int top = g_bar_y - r.y;
        if (left < 0) left = 0;
        if (top < 0) top = 0;
        gtk_layer_set_margin(GTK_WINDOW(g_window), GTK_LAYER_SHELL_EDGE_LEFT, left);
        gtk_layer_set_margin(GTK_WINDOW(g_window), GTK_LAYER_SHELL_EDGE_TOP, top);
        return;
    }
    if (goBarUIMovePlain(g_bar_x, g_bar_y)) return;
    gtk_window_move(GTK_WINDOW(g_window), g_bar_x, g_bar_y);
}

static void set_widget_cursor(GtkWidget *w, const char *name) {
    if (!w) return;
    GdkWindow *win = gtk_widget_get_window(w);
    if (!win) return;
    GdkCursor *cursor = gdk_cursor_new_from_name(gdk_window_get_display(win), name);
    if (!cursor) return;
    gdk_window_set_cursor(win, cursor);
    g_object_unref(cursor);
}

static void css_add_class(GtkWidget *w, const char *cls, gboolean on) {
    if (!w) return;
    GtkStyleContext *sc = gtk_widget_get_style_context(w);
    if (on) gtk_style_context_add_class(sc, cls);
    else gtk_style_context_remove_class(sc, cls);
}

static void set_phase_state(int ph) {
    g_phase = ph;
    g_phase_started = g_get_monotonic_time();
    g_phase_shown_sec = -1;
    int processing = (ph == PHASE_LOADING || ph == PHASE_FINISHING || ph == PHASE_CLEANING);
    if (g_pie) {
        gtk_widget_set_visible(g_pie, processing);
    }
    if (g_phase_label) gtk_label_set_text(GTK_LABEL(g_phase_label), PHASE_LABELS[ph]);
    if (g_phase_label) {
        css_add_class(g_phase_label, "rec", ph == PHASE_RECORDING);
        css_add_class(g_phase_label, "proc", ph == PHASE_LOADING || ph == PHASE_FINISHING || ph == PHASE_CLEANING);
        css_add_class(g_phase_label, "saved", ph == PHASE_DONE);
        css_add_class(g_phase_label, "err", ph == PHASE_ERROR);
    }
    if (g_root) {
        css_add_class(g_root, "recording", ph == PHASE_RECORDING);
        css_add_class(g_root, "processing", ph == PHASE_LOADING || ph == PHASE_FINISHING || ph == PHASE_CLEANING);
        css_add_class(g_root, "saved", ph == PHASE_DONE);
        css_add_class(g_root, "error", ph == PHASE_ERROR);
    }
    update_placeholder();
    if (g_wave) gtk_widget_queue_draw(g_wave);
    if (g_dot) gtk_widget_queue_draw(g_dot);
}

static void free_old_words(void) {
    if (g_old_words) {
        g_strfreev(g_old_words);
        g_old_words = NULL;
    }
    g_old_word_count = 0;
}

static void set_current_text(const char *text) {
    g_free(g_current_text);
    g_current_text = g_strdup(text ? text : "");
}

static int count_lines_height(const char *text) {
    if (!text || !*text) return 0;
    PangoLayout *layout = gtk_widget_create_pango_layout(g_text, text);
    pango_layout_set_width(layout, BAR_TEXT_WIDTH * PANGO_SCALE);
    pango_layout_set_wrap(layout, PANGO_WRAP_WORD_CHAR);
    int w = 0, h = 0;
    pango_layout_get_pixel_size(layout, &w, &h);
    g_object_unref(layout);
    return h;
}

static void update_placeholder(void) {
    if (!g_placeholder) return;
    int empty = (!g_current_text || !*g_current_text);
    int show = (g_phase == PHASE_RECORDING && empty);
    if (show) gtk_widget_show(g_placeholder);
    else gtk_widget_hide(g_placeholder);
}

static void update_height(void) {
    if (!g_window) return;
    int text_h = count_lines_height(g_current_text);
    if (text_h == 0 && g_phase == PHASE_RECORDING) text_h = 22; /* listening... line */
    int desired = BAR_TOP_ROW + (text_h > 0 ? text_h + 14 : 2);
    if (desired < BAR_MIN_HEIGHT) desired = BAR_MIN_HEIGHT;
    if (desired > BAR_MAX_HEIGHT) desired = BAR_MAX_HEIGHT;
    if (desired == g_height) return;
    g_height = desired;
    gtk_widget_set_size_request(GTK_WIDGET(g_window), BAR_WIDTH, g_height);
    gtk_window_resize(GTK_WINDOW(g_window), BAR_WIDTH, g_height);
}

static gboolean scroll_to_bottom_idle(gpointer data) {
    (void)data;
    if (!g_scroll) return G_SOURCE_REMOVE;
    GtkAdjustment *adj = gtk_scrolled_window_get_vadjustment(GTK_SCROLLED_WINDOW(g_scroll));
    if (!adj) return G_SOURCE_REMOVE;
    double upper = gtk_adjustment_get_upper(adj);
    double page = gtk_adjustment_get_page_size(adj);
    double target = upper - page;
    if (target < 0) target = 0;
    gtk_adjustment_set_value(adj, target);
    return G_SOURCE_REMOVE;
}

static int split_words(const char *text, char ***out) {
    char **words = g_new0(char *, 64);
    int cap = 64, n = 0;
    const char *p = text ? text : "";
    while (*p) {
        while (*p && g_ascii_isspace(*p)) p++;
        if (!*p) break;
        const char *start = p;
        while (*p && !g_ascii_isspace(*p)) p++;
        if (n + 1 >= cap) {
            int old_cap = cap;
            cap *= 2;
            words = g_renew(char *, words, cap);
            memset(words + old_cap, 0, (size_t)(cap - old_cap) * sizeof(char *));
        }
        words[n++] = g_strndup(start, (gsize)(p - start));
    }
    words = g_renew(char *, words, n + 1);
    words[n] = NULL;
    *out = words;
    return n;
}

static void render_snapshot(const char *snapshot) {
    if (!g_buffer || !g_text) return;

    GtkAdjustment *adj = gtk_scrolled_window_get_vadjustment(GTK_SCROLLED_WINDOW(g_scroll));
    gboolean near_bottom = TRUE;
    if (adj) {
        double upper = gtk_adjustment_get_upper(adj);
        double page = gtk_adjustment_get_page_size(adj);
        double val = gtk_adjustment_get_value(adj);
        near_bottom = (upper - page - val) < 40.0;
    }

    char **new_words = NULL;
    int new_count = split_words(snapshot, &new_words);
    int pfx = 0;
    while (pfx < g_old_word_count && pfx < new_count && strcmp(g_old_words[pfx], new_words[pfx]) == 0) pfx++;

    gtk_text_buffer_set_text(g_buffer, "", -1);
    GtkTextIter end;
    gtk_text_buffer_get_end_iter(g_buffer, &end);
    for (int i = 0; i < new_count; i++) {
        const char *tag = "confirmed";
        if (i >= pfx) {
            if (i >= g_old_word_count) tag = "new";
            else tag = "tail";
        }
        gtk_text_buffer_insert_with_tags_by_name(g_buffer, &end, new_words[i], -1, tag, NULL);
        if (i + 1 < new_count) gtk_text_buffer_insert(g_buffer, &end, " ", -1);
    }

    free_old_words();
    g_old_words = new_words;
    g_old_word_count = new_count;
    set_current_text(snapshot);
    update_placeholder();
    update_height();
    if (near_bottom) g_idle_add(scroll_to_bottom_idle, NULL);
}

static void render_snapshot_parts(const char *confirmed, const char *partial) {
    if (!g_buffer || !g_text) return;

    GtkAdjustment *adj = gtk_scrolled_window_get_vadjustment(GTK_SCROLLED_WINDOW(g_scroll));
    gboolean near_bottom = TRUE;
    if (adj) {
        double upper = gtk_adjustment_get_upper(adj);
        double page = gtk_adjustment_get_page_size(adj);
        double val = gtk_adjustment_get_value(adj);
        near_bottom = (upper - page - val) < 40.0;
    }

    const char *c = confirmed ? confirmed : "";
    const char *t = partial ? partial : "";
    free_old_words();
    gtk_text_buffer_set_text(g_buffer, "", -1);
    GtkTextIter end;
    gtk_text_buffer_get_end_iter(g_buffer, &end);
    if (*c) {
        gtk_text_buffer_insert_with_tags_by_name(g_buffer, &end, c, -1, "confirmed", NULL);
    }
    if (*c && *t) {
        gtk_text_buffer_insert(g_buffer, &end, " ", -1);
    }
    if (*t) {
        gtk_text_buffer_insert_with_tags_by_name(g_buffer, &end, t, -1, "tail", NULL);
    }
    char *combined = NULL;
    if (*c && *t) combined = g_strdup_printf("%s %s", c, t);
    else combined = g_strdup(*c ? c : t);
    set_current_text(combined);
    g_free(combined);
    update_placeholder();
    update_height();
    if (near_bottom) g_idle_add(scroll_to_bottom_idle, NULL);
}

static void render_done(const char *text, const char *err) {
    if (!g_buffer) return;
    free_old_words();
    gtk_text_buffer_set_text(g_buffer, "", -1);
    GtkTextIter end;
    gtk_text_buffer_get_end_iter(g_buffer, &end);
    const char *body = (err && *err) ? err : (text ? text : "");
    const char *tag = (err && *err) ? "error" : "confirmed";
    gtk_text_buffer_insert_with_tags_by_name(g_buffer, &end, body, -1, tag, NULL);
    set_current_text(body);
    if (err && *err) set_phase_state(PHASE_ERROR);
    else set_phase_state(PHASE_DONE);
    update_placeholder();
    update_height();
    g_idle_add(scroll_to_bottom_idle, GINT_TO_POINTER(1));
}

static void reset_for_recording(void) {
    free_old_words();
    gtk_text_buffer_set_text(g_buffer, "", -1);
    set_current_text("");
    g_elapsed = 0;
    if (g_timer) gtk_label_set_text(GTK_LABEL(g_timer), "0:00");
    update_placeholder();
    update_height();
}

static gboolean post_idle(gpointer data) {
    Post *p = (Post *)data;
    switch (p->kind) {
    case POST_PHASE: {
        const char *ph = p->text ? p->text : "idle";
        int next = PHASE_IDLE;
        if (strcmp(ph, "loading") == 0) next = PHASE_LOADING;
        else if (strcmp(ph, "recording") == 0) next = PHASE_RECORDING;
        else if (strcmp(ph, "finishing") == 0) next = PHASE_FINISHING;
        else if (strcmp(ph, "cleaning") == 0) next = PHASE_CLEANING;
        else if (strcmp(ph, "done") == 0) next = PHASE_DONE;
        if (next == PHASE_LOADING || next == PHASE_RECORDING) {
            set_phase_state(next);
            reset_for_recording();
        } else if (next == PHASE_IDLE) {
            set_phase_state(next);
            reset_for_recording();
        } else {
            set_phase_state(next);
        }
        break;
    }
    case POST_SNAPSHOT:
        render_snapshot(p->text ? p->text : "");
        break;
    case POST_SNAPSHOT_PARTS:
        render_snapshot_parts(p->text ? p->text : "", p->err ? p->err : "");
        break;
    case POST_DONE:
        render_done(p->text, p->err);
        break;
    case POST_FINAL:
        free_old_words();
        gtk_text_buffer_set_text(g_buffer, "", -1);
        {
            GtkTextIter end;
            gtk_text_buffer_get_end_iter(g_buffer, &end);
            gtk_text_buffer_insert_with_tags_by_name(g_buffer, &end, p->text ? p->text : "", -1, "confirmed", NULL);
        }
        set_current_text(p->text ? p->text : "");
        update_placeholder();
        update_height();
        g_idle_add(scroll_to_bottom_idle, GINT_TO_POINTER(1));
        break;
    case POST_LEVEL:
        g_level = p->value;
        break;
    case POST_ELAPSED:
        g_elapsed = p->ivalue;
        if (g_timer) {
            char buf[32];
            snprintf(buf, sizeof(buf), "%d:%02d", g_elapsed / 60, g_elapsed % 60);
            gtk_label_set_text(GTK_LABEL(g_timer), buf);
        }
        break;
    case POST_THEME: {
        int next = parse_theme(p->text);
        if (next != g_theme) {
            g_theme = next;
            int light = resolve_light_theme();
            if (light != g_light) {
                g_light = light;
                apply_css();
                update_text_tag_colors();
                if (g_dot) gtk_widget_queue_draw(g_dot);
                if (g_wave) gtk_widget_queue_draw(g_wave);
                if (g_drag_handle) gtk_widget_queue_draw(g_drag_handle);
            }
        }
        break;
    }
    }
    g_free(p->text);
    g_free(p->err);
    g_free(p);
    return G_SOURCE_REMOVE;
}

static void post_new(int kind, const char *text, const char *err, double value, int ivalue) {
    Post *p = g_new0(Post, 1);
    p->kind = kind;
    p->text = text ? g_strdup(text) : NULL;
    p->err = err ? g_strdup(err) : NULL;
    p->value = value;
    p->ivalue = ivalue;
    g_idle_add(post_idle, p);
}

static gboolean pie_draw_cb(GtkWidget *widget, cairo_t *cr, gpointer data) {
    (void)data;
    int w = gtk_widget_get_allocated_width(widget);
    int h = gtk_widget_get_allocated_height(widget);
    double cx = w / 2.0, cy = h / 2.0, r = (w < h ? w : h) / 2.0 - 1.0;
    if (r < 2) r = 2;
    double bg[3] = {0.46, 0.49, 0.54};
    double fg[3] = {0.306, 0.871, 0.639};
    if (g_light) {
        bg[0] = 0.39; bg[1] = 0.40; bg[2] = 0.43;
        fg[0] = 0.031; fg[1] = 0.361; fg[2] = 0.243;
    }
    cairo_arc(cr, cx, cy, r, 0, 2 * G_PI);
    cairo_set_source_rgba(cr, bg[0], bg[1], bg[2], 0.22);
    cairo_fill(cr);
    cairo_move_to(cr, cx, cy);
    cairo_arc(cr, cx, cy, r, g_pie_angle, g_pie_angle + G_PI / 2);
    cairo_close_path(cr);
    cairo_set_source_rgba(cr, fg[0], fg[1], fg[2], 0.95);
    cairo_fill(cr);
    return TRUE;
}

static gboolean dot_draw_cb(GtkWidget *widget, cairo_t *cr, gpointer data) {
    (void)data;
    int w = gtk_widget_get_allocated_width(widget);
    int h = gtk_widget_get_allocated_height(widget);
    double cx = w / 2.0, cy = h / 2.0, r = 4.0;
    double alpha = 0.9;
    double color[3] = {0.65, 0.68, 0.72}; /* idle */
    switch (g_phase) {
    case PHASE_LOADING:
    case PHASE_FINISHING:
    case PHASE_CLEANING:
        color[0] = 0.886; color[1] = 0.706; color[2] = 0.373;
        alpha = 0.85;
        break;
    case PHASE_RECORDING:
    case PHASE_DONE:
        color[0] = 0.306; color[1] = 0.871; color[2] = 0.639;
        alpha = 1.0;
        break;
    case PHASE_ERROR:
        color[0] = 0.898; color[1] = 0.282; color[2] = 0.302;
        alpha = 1.0;
        break;
    default:
        alpha = 0.72;
        break;
    }
    if (g_light) {
        switch (g_phase) {
        case PHASE_LOADING:
        case PHASE_FINISHING:
        case PHASE_CLEANING:
            color[0] = 0.604; color[1] = 0.357; color[2] = 0.0; alpha = 0.9;
            break;
        case PHASE_RECORDING:
        case PHASE_DONE:
            color[0] = 0.031; color[1] = 0.361; color[2] = 0.243; alpha = 1.0;
            break;
        case PHASE_ERROR:
            color[0] = 0.702; color[1] = 0.149; color[2] = 0.118; alpha = 1.0;
            break;
        default:
            color[0] = 0.35; color[1] = 0.38; color[2] = 0.42; alpha = 0.55;
            break;
        }
    }
    cairo_set_source_rgba(cr, color[0], color[1], color[2], alpha);
    cairo_arc(cr, cx, cy, r, 0, 2 * G_PI);
    cairo_fill(cr);
    return TRUE;
}

static gboolean wave_draw_cb(GtkWidget *widget, cairo_t *cr, gpointer data) {
    (void)data;
    int w = gtk_widget_get_allocated_width(widget);
    int h = gtk_widget_get_allocated_height(widget);
    (void)w;
    double bw = 4.0, gap = 3.0;
    int speaking = (g_phase == PHASE_RECORDING && g_level > 0.025);
    double wr = speaking ? 0.306 : 0.46;
    double wg = speaking ? 0.871 : 0.49;
    double wb = speaking ? 0.639 : 0.54;
    if (g_light) {
        if (speaking) { wr = 0.031; wg = 0.361; wb = 0.243; }
        else { wr = 0.39; wg = 0.40; wb = 0.43; }
    }
    for (int i = 0; i < 8; i++) {
        double bh = g_bars[i] * (h - 4.0);
        if (bh < 3.0) bh = 3.0;
        double x = i * (bw + gap);
        double y = (h - bh) / 2.0;
        double alpha = speaking ? (0.35 + g_bars[i] * 0.65) : 0.32;
        if (g_light && !speaking) alpha = 0.45;
        cairo_set_source_rgba(cr, wr, wg, wb, alpha);
        cairo_rectangle(cr, x, y, bw, bh);
        cairo_fill(cr);
    }
    return TRUE;
}

static gboolean tick_cb(gpointer data) {
    (void)data;
    gint64 now = g_get_monotonic_time();
    double t = now / 90000.0;
    if (g_phase == PHASE_LOADING || g_phase == PHASE_FINISHING || g_phase == PHASE_CLEANING) {
        g_pie_angle += 0.16;
        if (g_pie_angle > 2 * G_PI) g_pie_angle -= 2 * G_PI;
        if (g_pie) gtk_widget_queue_draw(g_pie);
        int sec = (int)((now - g_phase_started) / 1000000);
        if (g_phase_label && sec != g_phase_shown_sec) {
            char buf[64];
            snprintf(buf, sizeof(buf), "%s %ds", PHASE_LABELS[g_phase], sec);
            gtk_label_set_text(GTK_LABEL(g_phase_label), buf);
            g_phase_shown_sec = sec;
        }
    } else {
        g_pie_angle = 0;
    }
    for (int i = 0; i < 8; i++) {
        if (g_phase == PHASE_RECORDING) {
            double wiggle = 0.75 + 0.25 * sin(t + i * 1.7);
            double target = g_level * wiggle;
            if (target < 0.08) target = 0.08;
            if (target > 1.0) target = 1.0;
            g_targets[i] = target;
            g_bars[i] += (g_targets[i] - g_bars[i]) * 0.35;
        } else if (g_phase == PHASE_FINISHING || g_phase == PHASE_CLEANING || g_phase == PHASE_LOADING) {
            g_targets[i] = 0.06;
            g_bars[i] += (g_targets[i] - g_bars[i]) * 0.08;
        } else {
            g_targets[i] = 0.05;
            g_bars[i] += (g_targets[i] - g_bars[i]) * 0.08;
        }
    }
    if (g_wave) gtk_widget_queue_draw(g_wave);
    if (g_dot) gtk_widget_queue_draw(g_dot);
    return G_SOURCE_CONTINUE;
}

static gboolean apply_position_idle(gpointer data) {
    (void)data;
    apply_bar_position();
    return G_SOURCE_REMOVE;
}

static gboolean apply_position_timeout_cb(gpointer data) {
    (void)data;
    apply_bar_position();
    return G_SOURCE_REMOVE;
}

static gboolean reclamp_idle(gpointer data) {
    (void)data;
    if (!g_window || g_native_drag) return G_SOURCE_REMOVE;
    int n = monitor_count();
    if (g_monitor_index < 0 || g_monitor_index >= n) {
        default_bar_position(default_monitor_index());
    } else {
        clamp_bar_position();
    }
    apply_bar_position();
    return G_SOURCE_REMOVE;
}

static void monitor_changed_cb(GdkDisplay *display, GdkMonitor *monitor, gpointer data) {
    (void)display;
    (void)monitor;
    (void)data;
    g_idle_add(reclamp_idle, NULL);
}

static gboolean map_event_cb(GtkWidget *widget, GdkEvent *event, gpointer data) {
    (void)widget;
    (void)event;
    (void)data;
    g_idle_add(apply_position_idle, NULL);
    g_timeout_add(60, apply_position_timeout_cb, NULL);
    g_timeout_add(220, apply_position_timeout_cb, NULL);
    return FALSE;
}

static gboolean show_idle(gpointer data) {
    (void)data;
    if (!g_window) return G_SOURCE_REMOVE;
    stop_native_drag(0);
    sync_focus_monitor();
    gtk_widget_show_all(g_window);
    update_placeholder();
    update_height();
    gtk_widget_set_size_request(GTK_WIDGET(g_window), BAR_WIDTH, g_height);
    gtk_window_resize(GTK_WINDOW(g_window), BAR_WIDTH, g_height);
    apply_bar_position();
    g_timeout_add(60, apply_position_timeout_cb, NULL);
    g_timeout_add(220, apply_position_timeout_cb, NULL);
    return G_SOURCE_REMOVE;
}

static gboolean hide_idle(gpointer data) {
    (void)data;
    if (g_dragging) finish_drag();
    stop_native_drag(1);
    if (g_window) gtk_widget_hide(g_window);
    return G_SOURCE_REMOVE;
}

static gboolean quit_idle(gpointer data) {
    (void)data;
    if (g_dragging) finish_drag();
    stop_native_drag(1);
    gtk_main_quit();
    return G_SOURCE_REMOVE;
}

static void close_clicked(GtkButton *button, gpointer data) {
    (void)button;
    (void)data;
    goBarUIQuit();
}

static gboolean key_press_cb(GtkWidget *widget, GdkEventKey *event, gpointer data) {
    (void)widget;
    (void)data;
    if (event && event->keyval == GDK_KEY_Escape) {
        goBarUIQuit();
        return TRUE;
    }
    return FALSE;
}

static gboolean drag_handle_draw_cb(GtkWidget *widget, cairo_t *cr, gpointer data) {
    (void)data;
    int w = gtk_widget_get_allocated_width(widget);
    int h = gtk_widget_get_allocated_height(widget);
    double cx = w / 2.0;
    double cy = h / 2.0;
    double alpha = (g_dragging || (g_native_drag && !g_native_saved)) ? 0.75 : 0.38;
    double r = 0.745, g = 0.780, b = 0.824;
    if (g_light) {
        r = 0.35; g = 0.38; b = 0.42;
        alpha = (g_dragging || (g_native_drag && !g_native_saved)) ? 0.9 : 0.55;
    }
    cairo_set_source_rgba(cr, r, g, b, alpha);
    for (int col = -1; col <= 1; col += 2) {
        for (int row = -1; row <= 1; row++) {
            cairo_arc(cr, cx + col * 2.2, cy + row * 5.0, 1.25, 0, 2 * G_PI);
            cairo_fill(cr);
        }
    }
    return TRUE;
}

static void drag_handle_realize_cb(GtkWidget *widget, gpointer data) {
    (void)data;
    set_widget_cursor(widget, "grab");
}

static void start_drag_grab(void) {
    if (g_drag_grab_active || !g_window) return;
    gtk_grab_add(GTK_WIDGET(g_window));
    g_drag_grab_active = 1;
}

static void stop_drag_grab(void) {
    if (!g_drag_grab_active || !g_window) return;
    g_drag_grab_active = 0;
    gtk_grab_remove(GTK_WIDGET(g_window));
}

static void finish_drag(void) {
    if (!g_dragging) return;
    g_dragging = 0;
    g_drag_dirty = 0;
    if (g_drag_tick_id) {
        g_source_remove(g_drag_tick_id);
        g_drag_tick_id = 0;
    }
    stop_drag_grab();
    clamp_bar_position();
    apply_bar_position();
    goBarUISavePosition(g_bar_x, g_bar_y);
    goBarUIDragEnd();
    set_widget_cursor(g_drag_handle, "grab");
    set_widget_cursor(g_window, "default");
    if (g_drag_handle) gtk_widget_queue_draw(g_drag_handle);
}

// Layer-shell surfaces cannot ask the compositor for a native move, so the
// host path tracks the pointer itself: one cursor read and margin update per
// frame, with a GTK grab keeping events alive even if the surface lags.
static gboolean drag_tick_cb(gpointer data) {
    (void)data;
    if (!g_dragging) {
        g_drag_tick_id = 0;
        return G_SOURCE_REMOVE;
    }
    if (!g_drag_dirty) return G_SOURCE_CONTINUE;
    g_drag_dirty = 0;
    double px = 0, py = 0;
    if (!current_pointer_global(&px, &py)) return G_SOURCE_CONTINUE;
    int cx = (int)llround(px);
    int cy = (int)llround(py);
    int x = cx - g_drag_offset_x;
    int y = cy - g_drag_offset_y;
    int mon = monitor_containing(cx, cy);
    if (mon < 0) mon = monitor_nearest(cx, cy);
    g_monitor_index = mon;
    if (x == g_bar_x && y == g_bar_y) return G_SOURCE_CONTINUE;
    g_bar_x = x;
    g_bar_y = y;
    clamp_bar_position();
    apply_bar_position();
    return G_SOURCE_CONTINUE;
}

// Plain windows use the compositor's own interactive move (xdg_toplevel.move
// on Wayland, _NET_WM_MOVERESIZE on X11), exactly like a titlebar drag. The
// compositor owns the pointer grab and cursor, so there is no app-side cursor
// tracking, no window move loop and no feedback with the pointer. Position is
// read only, from a poll timer, and never written back with MoveWindow while
// the bar is visible. That keeps a click or drag from snapping the window to
// stale coordinates.
static void stop_native_drag(int save) {
    if (!g_native_drag && g_native_poll_id == 0) return;
    if (g_native_poll_id) {
        g_source_remove(g_native_poll_id);
        g_native_poll_id = 0;
    }
    if (g_native_drag) {
        int x = 0, y = 0;
        if (plain_window_position(&x, &y)) {
            g_bar_x = x;
            g_bar_y = y;
            g_native_pos_known = 1;
        }
        if (save && g_native_pos_known) {
            goBarUISavePosition(g_bar_x, g_bar_y);
        }
        goBarUIDragEnd();
        goBarUINativeDragLog(3, g_bar_x, g_bar_y);
    }
    goBarUINativeDragUnlock();
    g_native_drag = 0;
    g_native_stable = 0;
    g_native_saved = 0;
    g_native_unlocked = 0;
    if (g_drag_handle) gtk_widget_queue_draw(g_drag_handle);
}

static gboolean native_poll_cb(gpointer data) {
    (void)data;
    if (!g_native_drag) {
        g_native_poll_id = 0;
        return G_SOURCE_REMOVE;
    }
    int x = 0, y = 0;
    int moved = 0;
    if (plain_window_position(&x, &y)) {
        g_native_pos_known = 1;
        if (x != g_native_last_x || y != g_native_last_y) {
            g_native_last_x = x;
            g_native_last_y = y;
            g_bar_x = x;
            g_bar_y = y;
            g_native_stable = 0;
            g_native_saved = 0;
            moved = 1;
            goBarUINativeDragLog(1, x, y);
        }
    }
    if (!moved) g_native_stable++;
    if (g_native_stable >= 2 && !g_native_saved) {
        if (g_native_pos_known) {
            goBarUISavePosition(g_bar_x, g_bar_y);
            goBarUINativeDragLog(2, g_bar_x, g_bar_y);
        }
        g_native_saved = 1;
        if (g_drag_handle) gtk_widget_queue_draw(g_drag_handle);
    }
    if (!g_native_unlocked && g_native_stable >= 2) {
        g_native_unlocked = 1;
        goBarUINativeDragUnlock();
    }
    if (g_native_unlocked && g_native_stable >= 2) {
        goBarUIDragEnd();
    }
    return G_SOURCE_CONTINUE;
}

static gboolean drag_button_press_cb(GtkWidget *widget, GdkEventButton *event, gpointer data) {
    (void)widget;
    (void)data;
    if (event->button != 1) return FALSE;
    if (g_dragging) return FALSE;
    if (!g_use_layer) {
        // Start the compositor move before any synchronous IPC so the pointer
        // button serial is fresh and the drag has no artificial delay.
        g_native_drag = 1;
        g_native_saved = 0;
        g_native_stable = 0;
        g_native_unlocked = 0;
        g_native_pos_known = 0;
        g_native_last_x = g_bar_x;
        g_native_last_y = g_bar_y;
        int x = 0, y = 0;
        if (plain_window_position(&x, &y)) {
            g_native_last_x = x;
            g_native_last_y = y;
            g_native_pos_known = 1;
        }
        goBarUINativeDragLog(0, g_native_last_x, g_native_last_y);
        if (g_drag_handle) gtk_widget_queue_draw(g_drag_handle);
        goBarUINativeDragStart();
        gtk_window_begin_move_drag(GTK_WINDOW(g_window), event->button,
            (gint)llround(event->x_root), (gint)llround(event->y_root), event->time);
        if (!g_native_poll_id) g_native_poll_id = g_timeout_add(150, native_poll_cb, NULL);
        return TRUE;
    }
    goBarUIDragStart();
    double px = 0, py = 0;
    if (!event_pointer_global((GdkEvent *)event, &px, &py)) {
        px = g_bar_x + event->x;
        py = g_bar_y + event->y;
    }
    g_drag_offset_x = (int)llround(px) - g_bar_x;
    g_drag_offset_y = (int)llround(py) - g_bar_y;
    g_dragging = 1;
    g_drag_dirty = 0;
    start_drag_grab();
    set_widget_cursor(g_drag_handle, "grabbing");
    set_widget_cursor(g_window, "grabbing");
    if (g_drag_handle) gtk_widget_queue_draw(g_drag_handle);
    if (!g_drag_tick_id) g_drag_tick_id = g_timeout_add(16, drag_tick_cb, NULL);
    return TRUE;
}

static gboolean drag_motion_cb(GtkWidget *widget, GdkEventMotion *event, gpointer data) {
    (void)widget;
    (void)data;
    if (g_native_drag) return TRUE;
    if (!g_dragging) return FALSE;
    // A release can be lost while the compositor moves the window. Recover
    // from the button state instead of keeping the pointer grabbed.
    if (event && (event->state & GDK_BUTTON1_MASK) == 0 && event->type == GDK_MOTION_NOTIFY) {
        gboolean pressed = TRUE;
        if (event->device && event->window) {
            GdkModifierType mask = 0;
            gdk_device_get_state(event->device, event->window, NULL, &mask);
            pressed = (mask & GDK_BUTTON1_MASK) != 0;
        }
        if (!pressed) {
            finish_drag();
            return TRUE;
        }
    }
    g_drag_dirty = 1;
    return TRUE;
}

static gboolean drag_button_release_cb(GtkWidget *widget, GdkEventButton *event, gpointer data) {
    (void)widget;
    (void)data;
    if (event->button != 1) return FALSE;
    if (g_native_drag) return TRUE;
    if (!g_dragging) return FALSE;
    finish_drag();
    return TRUE;
}

static gboolean window_button_press_cb(GtkWidget *widget, GdkEventButton *event, gpointer data) {
    (void)widget;
    (void)event;
    (void)data;
    return FALSE;
}

static gboolean drag_grab_broken_cb(GtkWidget *widget, GdkEventGrabBroken *event, gpointer data) {
    (void)widget;
    (void)event;
    (void)data;
    if (g_dragging) finish_drag();
    return FALSE;
}

static gboolean drag_enter_cb(GtkWidget *widget, GdkEventCrossing *event, gpointer data) {
    (void)widget;
    (void)event;
    (void)data;
    if (!g_dragging) goBarUIHover();
    return FALSE;
}

static gboolean reset_position_idle(gpointer data) {
    (void)data;
    if (!g_window) return G_SOURCE_REMOVE;
    stop_native_drag(0);
    int idx = g_monitor_index;
    if (idx < 0 || idx >= monitor_count()) idx = default_monitor_index();
    default_bar_position(idx);
    apply_bar_position();
    goBarUISavePosition(g_bar_x, g_bar_y);
    return G_SOURCE_REMOVE;
}

static int parse_theme(const char *theme) {
    if (!theme) return 0;
    if (strcmp(theme, "dark") == 0) return 1;
    if (strcmp(theme, "light") == 0) return 2;
    return 0;
}

static int resolve_light_theme(void) {
    if (g_theme == 1) return 0;
    if (g_theme == 2) return 1;
    GtkSettings *settings = gtk_settings_get_default();
    if (!settings) return 0;
    gboolean prefer_dark = FALSE;
    char *name = NULL;
    g_object_get(settings,
        "gtk-application-prefer-dark-theme", &prefer_dark,
        "gtk-theme-name", &name, NULL);
    int light = 1;
    if (prefer_dark) light = 0;
    else if (name && (strstr(name, "dark") || strstr(name, "Dark"))) light = 0;
    if (name) g_free(name);
    return light;
}

static const char *DARK_COLORS =
    "@define-color canvas #0d0f13;\n"
    "@define-color text #e8e9ee;\n"
    "@define-color bar_bg #0d0f13;\n"
    "@define-color bar_line rgba(255,255,255,0.09);\n"
    "@define-color rec_bg #101412;\n"
    "@define-color rec_line rgba(78,222,163,0.34);\n"
    "@define-color proc_bg #101112;\n"
    "@define-color proc_line rgba(226,180,95,0.28);\n"
    "@define-color saved_bg #0e1211;\n"
    "@define-color saved_line rgba(78,222,163,0.28);\n"
    "@define-color err_bg #161113;\n"
    "@define-color err_line rgba(229,72,77,0.30);\n"
    "@define-color phase_text rgba(190,199,210,0.62);\n"
    "@define-color phase_bg rgba(255,255,255,0.045);\n"
    "@define-color rec_text #7ce8b5;\n"
    "@define-color rec_chip rgba(78,222,163,0.12);\n"
    "@define-color proc_text #e2c184;\n"
    "@define-color proc_chip rgba(226,180,95,0.11);\n"
    "@define-color saved_text #4edea3;\n"
    "@define-color err_text #ff8b8f;\n"
    "@define-color err_chip rgba(229,72,77,0.13);\n"
    "@define-color timer rgba(190,199,210,0.58);\n"
    "@define-color quit_text rgba(190,199,210,0.55);\n"
    "@define-color quit_hover_bg rgba(255,255,255,0.08);\n"
    "@define-color quit_active_bg rgba(255,255,255,0.14);\n"
    "@define-color placeholder rgba(190,199,210,0.55);\n";

static const char *LIGHT_COLORS =
    "@define-color canvas #faf9f5;\n"
    "@define-color text #16181a;\n"
    "@define-color bar_bg #eeede8;\n"
    "@define-color bar_line rgba(22,24,26,0.12);\n"
    "@define-color rec_bg #eef7f1;\n"
    "@define-color rec_line rgba(8,92,62,0.34);\n"
    "@define-color proc_bg #faf3e6;\n"
    "@define-color proc_line rgba(154,91,0,0.28);\n"
    "@define-color saved_bg #eef7f1;\n"
    "@define-color saved_line rgba(8,92,62,0.28);\n"
    "@define-color err_bg #fdf0ef;\n"
    "@define-color err_line rgba(179,38,30,0.30);\n"
    "@define-color phase_text #4a4d55;\n"
    "@define-color phase_bg rgba(22,24,26,0.05);\n"
    "@define-color rec_text #085c3e;\n"
    "@define-color rec_chip rgba(8,92,62,0.10);\n"
    "@define-color proc_text #9a5b00;\n"
    "@define-color proc_chip rgba(154,91,0,0.10);\n"
    "@define-color saved_text #085c3e;\n"
    "@define-color err_text #b3261e;\n"
    "@define-color err_chip rgba(179,38,30,0.10);\n"
    "@define-color timer #63666d;\n"
    "@define-color quit_text #63666d;\n"
    "@define-color quit_hover_bg rgba(22,24,26,0.06);\n"
    "@define-color quit_active_bg rgba(22,24,26,0.12);\n"
    "@define-color placeholder #63666d;\n";

static const char *BAR_RULES =
    "* { outline-style: none; outline-width: 0; outline-color: transparent; }\n"
    "window { background-color: @canvas; color: @text; font-family: Inter, system-ui, sans-serif; }\n"
    ".bar { background-color: @bar_bg; border: 1px solid @bar_line; border-radius: 8px; }\n"
    ".bar.recording { background-color: @rec_bg; border-color: @rec_line; }\n"
    ".bar.processing { background-color: @proc_bg; border-color: @proc_line; }\n"
    ".bar.saved { background-color: @saved_bg; border-color: @saved_line; }\n"
    ".bar.error { background-color: @err_bg; border-color: @err_line; }\n"
    ".toprow { min-height: 52px; padding: 0 10px 0 14px; }\n"
    ".phase { font-family: ui-monospace, 'JetBrains Mono', 'Cascadia Mono', Consolas, monospace; font-size: 10.5px; font-weight: 600; color: @phase_text; background-color: @phase_bg; padding: 2px 6px; border-radius: 4px; }\n"
    ".phase.rec { color: @rec_text; background-color: @rec_chip; }\n"
    ".phase.proc { color: @proc_text; background-color: @proc_chip; }\n"
    ".phase.saved { color: @saved_text; background-color: @rec_chip; }\n"
    ".phase.err { color: @err_text; background-color: @err_chip; }\n"
    ".timer { font-family: ui-monospace, 'JetBrains Mono', 'Cascadia Mono', Consolas, monospace; font-size: 11px; color: @timer; }\n"
    "button.quit, button.quit:hover, button.quit:active, button.quit:checked, button.quit:focus { background-color: transparent; background-image: none; border: none; box-shadow: none; text-shadow: none; padding: 0; margin: 0; min-width: 26px; min-height: 26px; border-radius: 7px; font-size: 11px; }\n"
    "button.quit { color: @quit_text; }\n"
    "button.quit:hover { color: @text; background-color: @quit_hover_bg; }\n"
    "button.quit:active { color: @text; background-color: @quit_active_bg; }\n"
    "button.quit label { color: inherit; background: none; background-image: none; }\n"
    "textview, textview text { background-color: transparent; color: @text; font-size: 12.5px; min-height: 0; }\n"
    "scrolledwindow { min-height: 0; }\n"
    ".placeholder { color: @placeholder; font-style: italic; font-size: 12.5px; }\n"
    "scrollbar { background-color: transparent; }\n"
    "scrolledwindow undershoot, scrolledwindow overshoot, scrolledwindow junction { background: none; background-image: none; border: none; box-shadow: none; padding: 0; }\n";

static void set_tag_color(GtkTextTag *tag, const char *hex) {
    if (!tag) return;
    GdkRGBA color;
    if (!gdk_rgba_parse(&color, hex)) return;
    g_object_set(tag, "foreground-rgba", &color, NULL);
}

static void update_text_tag_colors(void) {
    if (g_light) {
        set_tag_color(g_tag_confirmed, "#16181a");
        set_tag_color(g_tag_tail, "#63666d");
        set_tag_color(g_tag_new, "#085c3e");
        set_tag_color(g_tag_error, "#b3261e");
    } else {
        set_tag_color(g_tag_confirmed, "#e8e9ee");
        set_tag_color(g_tag_tail, "#9ba3b0");
        set_tag_color(g_tag_new, "#4edea3");
        set_tag_color(g_tag_error, "#e5484d");
    }
}

static void apply_css(void) {
    if (!g_css) {
        g_css = gtk_css_provider_new();
        gtk_style_context_add_provider_for_screen(gdk_screen_get_default(),
            GTK_STYLE_PROVIDER(g_css), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
    }
    const char *colors = g_light ? LIGHT_COLORS : DARK_COLORS;
    char *style = g_strdup_printf("%s\n%s", colors, BAR_RULES);
    gtk_css_provider_load_from_data(g_css, style, -1, NULL);
    g_free(style);
}

int barui_init(int mode, int initial_x, int initial_y, int has_position, const char *theme) {
    g_theme = parse_theme(theme);
    g_light = resolve_light_theme();
    if (!gtk_init_check(NULL, NULL)) {
        fprintf(stderr, "barui: gtk_init_check failed (no display?)\n");
        return 2;
    }
    int flatpak = g_getenv("FLATPAK_ID") != NULL ? 1 : 0;
    int supported = 0;
    if (mode != 2) {
        if (flatpak) {
            fprintf(stderr, "barui: Flatpak Wayland security-context hides zwlr_layer_shell_v1; using plain fallback\n");
        } else {
            supported = gtk_layer_is_supported() ? 1 : 0;
        }
    }
    g_use_layer = 0;
    if (mode == 1) {
        if (!supported) {
            fprintf(stderr, "barui: layer-shell requested but this display does not support zwlr_layer_shell_v1\n");
            return 2;
        }
        g_use_layer = 1;
    } else if (mode == 0) {
        g_use_layer = supported;
    }
    printf("barui: starting mode=%s supported=%d protocol=%u\n",
        g_use_layer ? "layer" : "plain", supported,
        supported ? gtk_layer_get_protocol_version() : 0);
    fflush(stdout);

    init_bar_position(has_position, initial_x, initial_y);
    apply_css();
    g_window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    gtk_window_set_title(GTK_WINDOW(g_window), "steno-live");
    gtk_window_set_default_icon_name("dev.aerosol.Steno");
    gtk_window_set_icon_name(GTK_WINDOW(g_window), "dev.aerosol.Steno");
    gtk_window_set_type_hint(GTK_WINDOW(g_window), GDK_WINDOW_TYPE_HINT_UTILITY);
    gtk_window_set_skip_taskbar_hint(GTK_WINDOW(g_window), TRUE);
    gtk_window_set_skip_pager_hint(GTK_WINDOW(g_window), TRUE);
    G_GNUC_BEGIN_IGNORE_DEPRECATIONS
    gtk_window_set_wmclass(GTK_WINDOW(g_window), "steno-live", "steno-live");
    G_GNUC_END_IGNORE_DEPRECATIONS
    gtk_window_set_default_size(GTK_WINDOW(g_window), BAR_WIDTH, BAR_MIN_HEIGHT);
    gtk_window_set_decorated(GTK_WINDOW(g_window), FALSE);
    gtk_window_set_accept_focus(GTK_WINDOW(g_window), FALSE);
    gtk_window_set_focus_on_map(GTK_WINDOW(g_window), FALSE);
    gtk_window_set_keep_above(GTK_WINDOW(g_window), TRUE);
    gtk_widget_add_events(g_window,
        GDK_ENTER_NOTIFY_MASK | GDK_LEAVE_NOTIFY_MASK |
        GDK_POINTER_MOTION_MASK | GDK_BUTTON1_MOTION_MASK |
        GDK_BUTTON_PRESS_MASK | GDK_BUTTON_RELEASE_MASK |
        GDK_KEY_PRESS_MASK);

    if (g_use_layer) {
        gtk_layer_init_for_window(GTK_WINDOW(g_window));
        gtk_layer_set_namespace(GTK_WINDOW(g_window), "steno");
        gtk_layer_set_layer(GTK_WINDOW(g_window), GTK_LAYER_SHELL_LAYER_OVERLAY);
        gtk_layer_set_keyboard_mode(GTK_WINDOW(g_window), GTK_LAYER_SHELL_KEYBOARD_MODE_NONE);
        gtk_layer_set_exclusive_zone(GTK_WINDOW(g_window), -1);
    }
    g_signal_connect(g_window, "map-event", G_CALLBACK(map_event_cb), NULL);
    g_signal_connect(g_window, "enter-notify-event", G_CALLBACK(drag_enter_cb), NULL);
    g_signal_connect(g_window, "key-press-event", G_CALLBACK(key_press_cb), NULL);
    GdkDisplay *display = gdk_display_get_default();
    if (display) {
        g_signal_connect(display, "monitor-added", G_CALLBACK(monitor_changed_cb), NULL);
        g_signal_connect(display, "monitor-removed", G_CALLBACK(monitor_changed_cb), NULL);
    }

    g_root = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    css_add_class(g_root, "bar", TRUE);
    gtk_container_add(GTK_CONTAINER(g_window), g_root);

    g_toprow = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 11);
    css_add_class(g_toprow, "toprow", TRUE);
    gtk_box_pack_start(GTK_BOX(g_root), g_toprow, FALSE, FALSE, 0);

    g_drag_handle = gtk_drawing_area_new();
    gtk_widget_set_size_request(g_drag_handle, 12, 26);
    gtk_widget_set_valign(g_drag_handle, GTK_ALIGN_CENTER);
    gtk_widget_add_events(g_drag_handle,
        GDK_BUTTON_PRESS_MASK | GDK_BUTTON_RELEASE_MASK | GDK_POINTER_MOTION_MASK |
        GDK_BUTTON1_MOTION_MASK | GDK_ENTER_NOTIFY_MASK);
    g_signal_connect(g_drag_handle, "draw", G_CALLBACK(drag_handle_draw_cb), NULL);
    g_signal_connect(g_drag_handle, "realize", G_CALLBACK(drag_handle_realize_cb), NULL);
    g_signal_connect(g_drag_handle, "button-press-event", G_CALLBACK(drag_button_press_cb), NULL);
    g_signal_connect(g_drag_handle, "motion-notify-event", G_CALLBACK(drag_motion_cb), NULL);
    g_signal_connect(g_drag_handle, "button-release-event", G_CALLBACK(drag_button_release_cb), NULL);
    g_signal_connect(g_drag_handle, "enter-notify-event", G_CALLBACK(drag_enter_cb), NULL);
    g_signal_connect(g_window, "motion-notify-event", G_CALLBACK(drag_motion_cb), NULL);
    g_signal_connect(g_window, "button-press-event", G_CALLBACK(window_button_press_cb), NULL);
    g_signal_connect(g_window, "button-release-event", G_CALLBACK(drag_button_release_cb), NULL);
    g_signal_connect(g_window, "grab-broken-event", G_CALLBACK(drag_grab_broken_cb), NULL);
    gtk_box_pack_start(GTK_BOX(g_toprow), g_drag_handle, FALSE, FALSE, 0);

    g_dot = gtk_drawing_area_new();
    gtk_widget_set_size_request(g_dot, 10, 10);
    g_signal_connect(g_dot, "draw", G_CALLBACK(dot_draw_cb), NULL);
    gtk_box_pack_start(GTK_BOX(g_toprow), g_dot, FALSE, FALSE, 0);

    g_pie = gtk_drawing_area_new();
    gtk_widget_set_size_request(g_pie, 12, 12);
    gtk_widget_set_valign(g_pie, GTK_ALIGN_CENTER);
    gtk_widget_set_no_show_all(g_pie, TRUE);
    gtk_widget_hide(g_pie);
    g_signal_connect(g_pie, "draw", G_CALLBACK(pie_draw_cb), NULL);
    gtk_box_pack_start(GTK_BOX(g_toprow), g_pie, FALSE, FALSE, 0);

    g_phase_label = gtk_label_new("Ready");
    css_add_class(g_phase_label, "phase", TRUE);
    gtk_label_set_xalign(GTK_LABEL(g_phase_label), 0.0f);
    gtk_widget_set_valign(g_phase_label, GTK_ALIGN_CENTER);
    gtk_box_pack_start(GTK_BOX(g_toprow), g_phase_label, FALSE, FALSE, 0);

    GtkWidget *spacer = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
    gtk_widget_set_hexpand(spacer, TRUE);
    gtk_box_pack_start(GTK_BOX(g_toprow), spacer, TRUE, TRUE, 0);

    g_wave = gtk_drawing_area_new();
    gtk_widget_set_size_request(g_wave, 56, 26);
    g_signal_connect(g_wave, "draw", G_CALLBACK(wave_draw_cb), NULL);
    gtk_box_pack_start(GTK_BOX(g_toprow), g_wave, FALSE, FALSE, 0);

    g_timer = gtk_label_new("0:00");
    css_add_class(g_timer, "timer", TRUE);
    gtk_widget_set_valign(g_timer, GTK_ALIGN_CENTER);
    gtk_box_pack_start(GTK_BOX(g_toprow), g_timer, FALSE, FALSE, 0);

    GtkWidget *quit = gtk_button_new_with_label("✕");
    css_add_class(quit, "quit", TRUE);
    gtk_widget_set_size_request(quit, 26, 26);
    gtk_widget_set_halign(quit, GTK_ALIGN_CENTER);
    gtk_widget_set_valign(quit, GTK_ALIGN_CENTER);
    gtk_widget_set_can_focus(quit, FALSE);
    gtk_button_set_relief(GTK_BUTTON(quit), GTK_RELIEF_NONE);
    g_signal_connect(quit, "clicked", G_CALLBACK(close_clicked), NULL);
    gtk_box_pack_start(GTK_BOX(g_toprow), quit, FALSE, FALSE, 0);

    GtkWidget *overlay = gtk_overlay_new();
    gtk_box_pack_start(GTK_BOX(g_root), overlay, TRUE, TRUE, 0);

    g_scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(g_scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
    gtk_scrolled_window_set_overlay_scrolling(GTK_SCROLLED_WINDOW(g_scroll), TRUE);
    gtk_scrolled_window_set_min_content_height(GTK_SCROLLED_WINDOW(g_scroll), 0);
    gtk_widget_set_size_request(g_scroll, -1, 0);
    gtk_container_add(GTK_CONTAINER(overlay), g_scroll);

    g_text = gtk_text_view_new();
    gtk_text_view_set_editable(GTK_TEXT_VIEW(g_text), FALSE);
    gtk_text_view_set_cursor_visible(GTK_TEXT_VIEW(g_text), FALSE);
    gtk_text_view_set_wrap_mode(GTK_TEXT_VIEW(g_text), GTK_WRAP_WORD_CHAR);
    gtk_text_view_set_left_margin(GTK_TEXT_VIEW(g_text), 16);
    gtk_text_view_set_right_margin(GTK_TEXT_VIEW(g_text), 16);
    gtk_text_view_set_top_margin(GTK_TEXT_VIEW(g_text), 2);
    gtk_text_view_set_bottom_margin(GTK_TEXT_VIEW(g_text), 12);
    gtk_widget_set_can_focus(GTK_WIDGET(g_text), FALSE);
    gtk_container_add(GTK_CONTAINER(g_scroll), g_text);
    g_buffer = gtk_text_view_get_buffer(GTK_TEXT_VIEW(g_text));
    g_tag_confirmed = gtk_text_buffer_create_tag(g_buffer, "confirmed", "foreground", "#e8e9ee", NULL);
    g_tag_tail = gtk_text_buffer_create_tag(g_buffer, "tail", "foreground", "#9ba3b0", "style", PANGO_STYLE_ITALIC, NULL);
    g_tag_new = gtk_text_buffer_create_tag(g_buffer, "new", "foreground", "#4edea3", NULL);
    g_tag_error = gtk_text_buffer_create_tag(g_buffer, "error", "foreground", "#e5484d", NULL);
    update_text_tag_colors();

    g_placeholder = gtk_label_new("listening…");
    css_add_class(g_placeholder, "placeholder", TRUE);
    gtk_widget_set_halign(g_placeholder, GTK_ALIGN_START);
    gtk_widget_set_valign(g_placeholder, GTK_ALIGN_START);
    gtk_widget_set_margin_start(g_placeholder, 16);
    gtk_widget_set_margin_top(g_placeholder, 2);
    gtk_overlay_add_overlay(GTK_OVERLAY(overlay), g_placeholder);
    gtk_widget_set_no_show_all(g_placeholder, TRUE);
    gtk_widget_hide(g_placeholder);

    for (int i = 0; i < 8; i++) { g_bars[i] = 0.12; g_targets[i] = 0.12; }
    set_phase_state(PHASE_IDLE);
    gtk_widget_set_size_request(GTK_WIDGET(g_window), BAR_WIDTH, BAR_MIN_HEIGHT);
    apply_bar_position();
    g_tick_id = g_timeout_add(30, tick_cb, NULL);
    return 0;
}

void barui_run(void) {
    gtk_main();
    if (g_tick_id) {
        g_source_remove(g_tick_id);
        g_tick_id = 0;
    }
}

void barui_show(void) { g_idle_add(show_idle, NULL); }
void barui_hide(void) { g_idle_add(hide_idle, NULL); }
void barui_exit(void) { g_idle_add(quit_idle, NULL); }
void barui_reset_position(void) { g_idle_add(reset_position_idle, NULL); }

void barui_post_phase(const char *phase) { post_new(POST_PHASE, phase, NULL, 0, 0); }
void barui_post_snapshot(const char *text) { post_new(POST_SNAPSHOT, text, NULL, 0, 0); }
void barui_post_snapshot_parts(const char *confirmed, const char *partial) { post_new(POST_SNAPSHOT_PARTS, confirmed, partial, 0, 0); }
void barui_post_done(const char *text, const char *err) { post_new(POST_DONE, text, err, 0, 0); }
void barui_post_final(const char *text) { post_new(POST_FINAL, text, NULL, 0, 0); }
void barui_post_level(double level) { post_new(POST_LEVEL, NULL, NULL, level, 0); }
void barui_post_elapsed(int seconds) { post_new(POST_ELAPSED, NULL, NULL, 0, seconds); }
void barui_post_theme(const char *theme) { post_new(POST_THEME, theme, NULL, 0, 0); }

typedef struct {
    GMutex mu;
    GCond cond;
    gboolean done;
    gboolean is_set;
    const char *input;
    char *result;
} ClipReq;

static gboolean clip_idle_cb(gpointer data) {
    ClipReq *req = (ClipReq *)data;
    GtkClipboard *cb = gtk_clipboard_get(GDK_SELECTION_CLIPBOARD);
    if (req->is_set) {
        gtk_clipboard_set_text(cb, req->input, -1);
        gtk_clipboard_set_text(gtk_clipboard_get(GDK_SELECTION_PRIMARY), req->input, -1);
    } else {
        req->result = gtk_clipboard_wait_for_text(cb);
    }
    g_mutex_lock(&req->mu);
    req->done = TRUE;
    g_cond_signal(&req->cond);
    g_mutex_unlock(&req->mu);
    return G_SOURCE_REMOVE;
}

static void clip_wait(ClipReq *req) {
    g_mutex_lock(&req->mu);
    while (!req->done) g_cond_wait(&req->cond, &req->mu);
    g_mutex_unlock(&req->mu);
}

char *barui_clipboard_get(void) {
    ClipReq req;
    g_mutex_init(&req.mu);
    g_cond_init(&req.cond);
    req.done = FALSE;
    req.is_set = FALSE;
    req.input = NULL;
    req.result = NULL;
    g_idle_add(clip_idle_cb, &req);
    clip_wait(&req);
    g_mutex_clear(&req.mu);
    g_cond_clear(&req.cond);
    return req.result;
}

void barui_clipboard_set(const char *text) {
    ClipReq req;
    g_mutex_init(&req.mu);
    g_cond_init(&req.cond);
    req.done = FALSE;
    req.is_set = TRUE;
    req.input = text;
    req.result = NULL;
    g_idle_add(clip_idle_cb, &req);
    clip_wait(&req);
    g_mutex_clear(&req.mu);
    g_cond_clear(&req.cond);
}

void barui_free(void *p) { g_free(p); }
