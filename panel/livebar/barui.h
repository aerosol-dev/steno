#ifndef STENO_BARUI_H
#define STENO_BARUI_H

int barui_init(int mode, int initial_x, int initial_y, int has_position, const char *theme);
void barui_run(void);
void barui_show(void);
void barui_hide(void);
void barui_exit(void);
void barui_reset_position(void);
void barui_post_phase(const char *phase);
void barui_post_snapshot(const char *text);
void barui_post_snapshot_parts(const char *confirmed, const char *partial);
void barui_post_done(const char *text, const char *err);
void barui_post_final(const char *text);
void barui_post_level(double level);
void barui_post_elapsed(int seconds);
void barui_post_theme(const char *theme);
char *barui_clipboard_get(void);
void barui_clipboard_set(const char *text);
void barui_free(void *p);

#endif
