package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"steno/config"
	"steno/store"
)

func TestSetCleanupOptionsAndProvider(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	cfg := config.Defaults()
	cfg.LLM = []config.LLMProfile{
		{Name: "one", URL: "https://one.example.com/v1", Model: "m1"},
		{Name: "two", URL: "https://two.example.com/v1", Model: "m2"},
	}
	cfg.Cleanup.Profile = "one"
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if errStr := a.SetCleanupOptions(CleanupOptionsInput{Style: "super_casual", SummarizeBullets: true}); errStr != "" {
		t.Fatalf("SetCleanupOptions: %s", errStr)
	}
	if errStr := a.SetCleanupOptions(CleanupOptionsInput{Style: "bogus"}); errStr == "" {
		t.Fatal("invalid style accepted")
	}
	if errStr := a.SetCleanupProvider("two"); errStr != "" {
		t.Fatalf("SetCleanupProvider: %s", errStr)
	}
	if errStr := a.SetCleanupProvider("missing"); errStr == "" {
		t.Fatal("unknown provider accepted")
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Profile != "two" || got.Cleanup.Style != config.CleanupStyleSuperCasual || !got.Cleanup.SummarizeBullets {
		t.Fatalf("cleanup = %+v", got.Cleanup)
	}
	if len(got.LLM) != 2 {
		t.Fatalf("providers changed: %+v", got.LLM)
	}
	// Switching while cleanup is enabled rejects incomplete providers.
	cfg = got
	cfg.Cleanup.Enabled = true
	cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: "incomplete", URL: "https://incomplete.example.com/v1"})
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	if errStr := a.SetCleanupProvider("incomplete"); errStr == "" {
		t.Fatal("incomplete provider accepted while cleanup is enabled")
	}
}

func TestSetKeepBarVisibleWhenIdleSavesConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	a := &App{}
	if errStr := a.SetKeepBarVisibleWhenIdle(true); errStr != "" {
		t.Fatalf("SetKeepBarVisibleWhenIdle: %s", errStr)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Dictation.KeepBarVisibleWhenIdle {
		t.Fatal("keep visible setting not saved")
	}
	if !a.LoadSettings().Dictation.KeepBarVisibleWhenIdle {
		t.Fatal("load settings missing keep visible setting")
	}
}

func TestHomeReportsReadinessAndRecentActivity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	// Create the legacy model file so auto resolves and is installed.
	legacy := config.Defaults().Asr.ParakeetModelPath
	if legacy == "" {
		legacy = "ggml-parakeet-tdt-0.6b-v3-q8_0.bin"
	}
	modelPath := legacy
	if err := os.MkdirAll(filepath.Dir(modelPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelPath, []byte("model"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &App{}
	st, err := a.openStore()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	if _, err := st.SaveDictation(t.Context(), store.DictationInput{
		StartedAt: started, DurationMS: 1500, Title: "Dictation test",
		Text: "hello there", RawText: "hello there", Model: "parakeet",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSession(t.Context(), store.Session{
		Kind: store.KindMeeting, Title: "Standup", StartedAt: started,
	}); err != nil {
		t.Fatal(err)
	}

	h := a.Home()
	if h.Error != "" {
		t.Fatal(h.Error)
	}
	if !h.ModelReady || !strings.Contains(h.ModelName, "Parakeet") {
		t.Fatalf("model readiness = %v %q", h.ModelReady, h.ModelName)
	}
	if h.RecentDictation == nil || h.RecentDictation.Title != "Dictation test" {
		t.Fatalf("recent dictation = %+v", h.RecentDictation)
	}
	if h.RecentMeeting == nil || h.RecentMeeting.Title != "Standup" {
		t.Fatalf("recent meeting = %+v", h.RecentMeeting)
	}
}

func TestUIOverhaulStaticContracts(t *testing.T) {
	htmlBytes, err := os.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	for _, want := range []string{
		`id="homeChecklistPanel"`, `id="homeModel"`, `id="homeMic"`, `id="homeRecentDictation"`, `id="homeRecentMeeting"`,
		`id="historyDetailEmpty"`, `id="meetingDetailEmpty"`,
		`class="settings-pane active" id="sec-cleanup"`, `data-settings-page="cleanup"`, `data-settings-page="advanced"`,
		`id="barKeepVisibleWhenIdle"`, `id="sec-danger"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("index.html missing %q", want)
		}
	}
	for _, gone := range []string{`data-page="agents"`, `Coming soon`, `grid-soon`, `themeSelect`, `id="configPath"`} {
		if strings.Contains(html, gone) {
			t.Fatalf("index.html still has placeholder %q", gone)
		}
	}
	jsBytes, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(jsBytes)
	for _, want := range []string{
		"showSettingsPane", "refreshHome", "SetCleanupOptions", "SetCleanupProvider", "SetKeepBarVisibleWhenIdle",
		"queueDictationSave", "saveMeetings", "saveAdvanced", "saveDanger", "historyDetailEmpty", "meetingDetailEmpty",
		"appearanceButtons", "SaveAppearance", "SetBarTheme",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("main.js missing %q", want)
		}
	}
	if strings.Contains(html, `style="`) {
		t.Fatal("inline style left in dashboard markup")
	}
	cssBytes, err := os.ReadFile("frontend/dist/style.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(cssBytes)
	for _, want := range []string{
		":focus-visible", "prefers-reduced-motion", "--font-mono", "tabular-nums", "--r-md", "--accent",
		".split-detail .page-actions, .split-detail .detail-actions", "margin-left: auto", "--logo-bg", ".brand-mark", ".appearance-btn",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("style.css missing %q", want)
		}
	}
	barBytes, err := os.ReadFile("../livebar/barui.c")
	if err != nil {
		t.Fatal(err)
	}
	barC := string(barBytes)
	for _, want := range []string{
		"gtk_grab_add(GTK_WIDGET(g_window))", "gtk_grab_remove(GTK_WIDGET(g_window))",
		"drag_tick_cb", "g_drag_tick_id",
		"gtk_window_begin_move_drag", "stop_native_drag", "native_poll_cb", "goBarUIPlainPosition",
		"goBarUINativeDragStart", "goBarUINativeDragUnlock", "LIGHT_COLORS", "@define-color", "mark_draw_cb", "g_mark",
		`g_signal_connect(g_window, "motion-notify-event", G_CALLBACK(drag_motion_cb), NULL)`,
		`g_signal_connect(g_window, "grab-broken-event", G_CALLBACK(drag_grab_broken_cb), NULL)`,
		"@define-color bar_bg", ".bar { background-color: @bar_bg;",
		".phase { font-family: ui-monospace, 'JetBrains Mono', 'Cascadia Mono', Consolas, monospace;",
	} {
		if !strings.Contains(barC, want) {
			t.Fatalf("barui.c missing %q", want)
		}
	}
	winBarBytes, err := os.ReadFile("../winbar/frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	winBar := string(winBarBytes)
	for _, want := range []string{
		"background: #0d0f13;", "border: 1px solid rgba(255, 255, 255, 0.09);",
		"#bar.recording { background: #101412; border-color: rgba(78, 222, 163, 0.34); }",
		"#bar.processing { background: #101112; border-color: rgba(226, 180, 95, 0.28); }",
		"#bar.saved { background: #0e1211; border-color: rgba(78, 222, 163, 0.28); }",
		"#bar.error { background: #161113; border-color: rgba(229, 72, 77, 0.30); }",
		"grid-template-columns: repeat(2, 2.5px);",
		"font-family: ui-monospace, 'JetBrains Mono', 'Cascadia Mono', Consolas, monospace;",
		"const rootState =", "listening…", "html[data-theme=\"light\"] #bar", `class="mark"`,
	} {
		if !strings.Contains(winBar, want) {
			t.Fatalf("winbar index.html missing %q", want)
		}
	}
	winWindowBytes, err := os.ReadFile("../winbar/window_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	winWindow := string(winWindowBytes)
	for _, want := range []string{"procGetWindowRect", "procGetAsyncKeyState", "pollPosition", "bar.SavePosition"} {
		if !strings.Contains(winWindow, want) {
			t.Fatalf("winbar window_windows.go missing %q", want)
		}
	}
	for _, want := range []string{
		`id="tourOverlay"`, `role="dialog"`, `aria-modal="true"`,
		`aria-labelledby="tourTitle"`, `aria-live="polite"`, `id="tourReplay"`, `src="tour.js"`,
		`id="tourProgressFill"`, `class="brand-mark"`, `id="appearance"`, `id="docsLink"`,
		`data-theme-value="system"`, `data-theme-value="dark"`, `data-theme-value="light"`,
		`readiness-panel`, `id="sec-cleanup"`, `id="meetingCard"`, `id="page-history"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("index.html missing tour contract %q", want)
		}
	}
	tourBytes, err := os.ReadFile("frontend/dist/tour.js")
	if err != nil {
		t.Fatal(err)
	}
	tour := string(tourBytes)
	for _, want := range []string{
		"const STEPS =", "tour-target", "prefers-reduced-motion", "event.key === 'Escape'",
		"SaveOnboarding", "tour-bar-mock", "tour-bar-grip", "tour-bar-placeholder", "tour-model", "DownloadModel", "model-progress", "showSettingsPane", "tourProgressFill",
		"tour-points", "tour-inline-keys", "tour-step-next", "tour-step-back", "tour-open", "placeCard",
	} {
		if !strings.Contains(tour, want) {
			t.Fatalf("tour.js missing %q", want)
		}
	}
	if strings.ContainsRune(tour, '\u2014') {
		t.Fatal("tour.js contains an em dash")
	}
	for _, want := range []string{
		".tour-overlay", ".tour-card", ".tour-target", ".tour-bar-mock", "@media (max-width: 720px)",
		".tour-progress-fill", ".tour-model", ".tour-points", ".tour-step-next", ".tour-step-back", "tour-drop", "transition: top 220ms ease, left 220ms ease",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("style.css missing tour style %q", want)
		}
	}
	for _, want := range []string{"Tour.init", "Tour.start", "tourReplay", "onboarding.show"} {
		if !strings.Contains(js, want) {
			t.Fatalf("main.js missing tour wiring %q", want)
		}
	}
	meetBarBytes, err := os.ReadFile("../meetbar/frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`class="mark"`, "mark-bars"} {
		if !strings.Contains(string(meetBarBytes), want) {
			t.Fatalf("meetbar index.html missing %q", want)
		}
	}
	for _, gone := range []string{"text-transform: uppercase", "inset 0 1px 0 var(--line-soft)"} {
		if strings.Contains(css, gone) {
			t.Fatalf("style.css still has %q", gone)
		}
	}
	for _, want := range []string{"enableArrowNavigation", "prefers-reduced-motion", "aria-live", "details[open]"} {
		if !strings.Contains(js, want) {
			t.Fatalf("main.js missing accessibility behavior %q", want)
		}
	}
}
