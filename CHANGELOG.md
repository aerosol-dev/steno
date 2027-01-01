# Changelog

Versioning uses `0.MINOR.PATCH-beta.N`. Feature milestones bump `MINOR`, bug fixes and small polish bump `PATCH`. `N` increments when re-cutting the same version. Releases before `0.6.1-beta.1` are renamed to match this scheme.

## Unreleased

### Dashboard

- Local AI providers (Ollama, LM Studio) work without an API key for dictation cleanup, meeting cleanup and meeting notes. The Ollama and LM Studio presets are treated as key optional, and any localhost endpoint is.

### Dashboard

- UX pass: clearer labels and hints everywhere, honest status text (dictation mic, cleanup scope, meeting refresh interval), plain-language settings (Paste delay, Noise filter, Final text), actionable empty states, a calendar step in the first-run walkthrough and Saved becomes Pasted on the dictation bar.
- Added Moonshine Streaming Tiny (50 MB), Small (199 MB) and Medium (296 MB) as opt-in English dictation models, a size and accuracy ladder under Unified English. Auto selection is unchanged.

## v0.9.4-beta.1 - Hold-to-talk, UI pass and dictation model ladder (2027-01-01)

### Dashboard

- Hold-to-talk mode for the dictation hotkey on Hyprland: hold to dictate, release to stop, tap for hands-free. Settings > Dictation.
- UX pass: clearer labels and hints everywhere, honest status text (dictation mic, cleanup scope, meeting refresh interval), plain-language settings (Paste delay, Noise filter, Final text), actionable empty states, a calendar step in the first-run walkthrough and Saved becomes Pasted on the dictation bar.
- Added Moonshine Streaming Tiny (50 MB), Small (199 MB) and Medium (296 MB) as opt-in English dictation models, a size and accuracy ladder under Unified English. Auto selection is unchanged.

## v0.9.3-beta.1 - Calendar, meeting ping and dictation finalize (2026-12-24)

### Dashboard

- Added a six-step first-run walkthrough covering dictation, AI cleanup, meetings and history, with an accent ring on the relevant element, a small dictation bar preview, an accent progress line and direction-aware motion.
- Back and Next both work. Escape saves the step and resumes there next launch, Skip stops auto-opening, and the `?` button in the sidebar footer replays it at any time.
- Walkthrough state is stored in `onboarding.json` under the app data folder.
- Added `ui.theme` with System, Dark and Light, defaulting to System. The dashboard applies it live and the Appearance control sits in the top right.
- Added a light palette for the dashboard, the compact meeting bar and both dictation bars. Theme changes are pushed to the resident dictation bar without a restart.
- Added the steno mark beside the sidebar wordmark, with light and dark variants.
- The walkthrough now offers a model download with a recommended model when dictation has none installed.
- Dictionary settings now suggest entries from recent raw versus cleaned dictations. Suggestions are grouped by term, show their variants and count, and are never saved until added.
- Dictionary terms and suggestions scroll when the lists get long.
- Added the Calendar page with a month grid, a day timeline under the calendar, ICS source management and clickable event links.
- Home shows the next calendar meeting, and a detected call prefills the calendar event title in the meeting prompt.
- Dictation language is a dropdown of supported languages, with a warning when the selected model does not support it.
- A meeting-time ping offers to record when a calendar event starts. Dismissal is remembered per event.
- Streaming dictation now finalizes with a full batch re-decode (asr.finalize), so the final text no longer inherits streaming chunk boundaries.
- Set the StenoLive window icon and utility window hints so it stays out of the dock where the desktop supports it.
- The dictation phase chip now shows Transcribing or Cleaning with a small pie indicator and elapsed seconds.
- The Hyprland runtime hotkey bind is restored automatically after a config reload, so the hotkey keeps working.
- Removed the walkthrough eyebrow labels, renamed the meetings step to `Meetings - Mic and system audio`, and rebuilt the dictation bar preview to match the real bar.

## v0.9.2-beta.1 - Cleanup failure handling and bar drag fixes (2026-12-22)

### AI cleanup reliability

- Dictation cleanup requests now time out after 30 seconds and cancel with the session instead of hanging for up to 10 minutes.
- Provider and network failures show short messages such as `API key rejected (401)`, `rate limited (429)` or `network error` in Settings and notifications.
- Failed or cancelled cleanup still pastes the raw transcript and reports that raw text was used. Meeting cleanup and notes notices use the same descriptions.

### Dictation bar dragging

- Linux plain GTK bar windows use the compositor native move without writing the position back through Hyprland while visible. Hyprland geometry is polled read-only and saved once settled.
- Hyprland drag startup sets a temporary `no_focus` property so the bar cannot steal focus. Focus handback uses a no-warp path that keeps the pointer in place.
- Windows bar dragging reads the native window rectangle, ignores movement while the mouse button is held and clamps and saves the position after release.

## v0.9.1-beta.1 - Windows meeting detection, notifications and UI parity (2026-12-22)

### Windows meeting detection

- Added a native Windows detector built from top-level window enumeration and active WASAPI capture sessions. It matches apps that currently hold the microphone and ignores system audio services and steno processes.
- Window matching uses process binary names so Chromium and Electron audio child processes resolve to the right browser or app window. Browser meetings recognize Google Meet, Zoom Web and Teams Web titles, and unknown microphone apps get a lower-confidence generic prompt.
- Settings > Meetings > Offer to record meetings is now available on Windows. Prompts stay off while recording or saving and clear when the call releases the microphone.

### Windows notifications

- Added notification-area balloons for meeting prompts and dictation errors. The dashboard tray icon is reused when present, with a temporary tray icon for resident-bar errors.
- Clicking a meeting notification restores the dashboard with the Start meeting and Dismiss prompt. Close clears the balloon when the prompt is resolved or hidden.

### Dictation bar UI parity

- Windows dictation bar borders, radii, state backgrounds and borders now match the Linux bar for Ready, Listening, Processing, Saved and Error.
- Aligned phase chip colors, grip dot geometry, waveform grey and active colors, mono font stack and transcript styles between Linux and Windows.
- Dashboard and meeting bar remain shared frontends across both OSes.

### Docs

- Updated the Windows test guide with meeting detection, notifications and ASR GPU fallback checks and removed the old detector/notification limits.

## v0.9.0-beta.1 - Streaming models, UI overhaul, dictionary and Windows beta (2026-12-22)

### Dictation bar and dashboard

- Reworked the dashboard with flatter hairline panels, smaller radii, shared tokens, focus-visible rings and reduced-motion support.
- Split Settings into focused panes: AI cleanup, Dictation, Dictionary, History, Meetings and Advanced with Danger zone inside Advanced. Row toggles and selects save automatically while provider config and stored key removal stay explicit.
- Home is now a dictation readiness screen with resident toggle, hotkey keycaps, model/microphone/cleanup state, first-run checklist and recent dictation and meeting links.
- History and Meetings use responsive split list/detail layouts with right-aligned detail actions and arrow-key navigation.
- Dictation and meeting bars use Ready, Loading, Listening, Processing, Saved and Error states with flat phase chips and grey idle waves that turn green only while speech is detected.
- The resident dictation bar is hidden at rest by default and appears from the hotkey or Open dictation bar. `dictation.keep_bar_visible_when_idle` opts into an always-visible bar.
- Escape cancels an active dictation like the bar close button.
- Plain GTK bar windows use the compositor's native interactive move for smooth dragging. Host layer-shell bars keep the grab and cursor-tracking fallback.
- Sidebar active state is an underline. Removed dot separators and provider summary clutter.

### Streaming ASR and models

- Parakeet GGUF models run through transcribe.cpp in `steno-asr-worker`. Parakeet Unified English streams with committed words normal and tentative words dim italic.
- Added the model catalog with Auto selection (Unified English for English, Parakeet v3 otherwise), per-model Download/Delete, size, language and streaming hints and installed state.
- Rolling live preview caps its re-decode window to 6 seconds. Stop reuses committed preview text and decodes only the uncommitted tail before falling back to a full VAD pass.
- VAD removes DC per frame and lowers the absolute floor to 0.002. Windows capture adds a per-channel DC blocker before AGC and downmix.
- Legacy Parakeet `.bin` remains the auto fallback when a catalog GGUF is not installed.

### AI cleanup and dictionary

- Cleanup styles: Professional, Natural and Super casual. Optional Summarize as bullets applies to dictation only and shows a lossy warning.
- Added provider presets and Cloudflare model discovery and headers. Providers can be renamed and stored keys removed.
- Added personal dictionary editing for terms and misheard variants, deterministic whole-word replacement in final dictation and cleanup prompt guidance.
- Raw transcript fallback remains on cleanup failure. Empty meeting note sections are trimmed.

### Windows beta

- Added the Windows 11 x64 build: Windows paths, single instance, `Shell_NotifyIconW` tray, Wails resident dictation bar, `RegisterHotKey` hotkey, Win32 clipboard with history exclusion, `SendInput` paste and Credential Manager secrets.
- WASAPI microphone capture and render loopback feed the shared dictation and meetings pipeline, including the Wails meeting bar, empty-channel handling and automatic level normalization.
- Windows builds include CPU and Vulkan engine DLLs with automatic CPU fallback, embedded steno icon and PerMonitorV2/long-path manifest.
- The Windows workflow uses UCRT64, builds all five executables and packages an MSI plus portable zip. The beta release attaches both artifacts.
- Dragging the Windows dictation bar clamps to the active monitor work area on release and keeps position persistence.
- Install steps, known limits and the manual test checklist are in `docs/windows-testing.md`.

## v0.8.0-beta.1 - Super casual cleanup and bullet summaries (2026-12-20)

### AI cleanup

- Added the Super casual cleanup style. It produces relaxed conversational text with lowercase sentence starts and most wording, while keeping proper nouns, acronyms and the pronoun "I" readable and avoiding invented slang.
- Meeting transcript cleanup supports Super casual through the shared cleanup style.
- Added Summarize as bullets under AI cleanup. When enabled, dictation uses a dedicated bullet-point prompt with short `- ` items covering key points, facts, requests, decisions and action items.
- The Settings > Cleanup option shows an amber warning box: rewrites dictation into a short bullet summary and may drop details or change wording.
- Bullet summary applies to dictation only. Meeting cleanup and notes are unaffected.
- Raw transcript fallback remains on LLM or parse failure.
- Added prompt, config, environment, settings, warning copy and raw-fallback tests.

## v0.7.3-beta.1 - Lower default bar position (2026-12-20)

### Dictation bar

- Changed the default top margin from 10 px to 100 px so newly placed and reset bars open lower below the top of the screen.
- Existing dragged positions still persist unchanged.

## v0.7.2-beta.1 - Focused monitor bar and dashboard window bounds (2026-12-20)

### Movable dictation bar

- The bar now selects the focused Hyprland monitor when it opens. A saved position is restored only when it belongs to that monitor, otherwise the bar opens top center of the focused monitor.
- Dragged placement still sticks on the focused monitor across restarts.
- Added `goBarUIFocusOrigin` from Hyprland focused monitor geometry with active-window fallback.

### Dashboard window

- Set explicit large Wails max bounds (`16384`) so Linux no longer substitutes the startup monitor size. The dashboard can resize, maximize and fullscreen to any monitor it moves to.
- SUPER+T now toggles tiled and floating back and forth cleanly, and fullscreen fills the current monitor and returns to the previous tiled state.
- Added a dashboard window options regression test.

## v0.7.1-beta.1 - X11 drag fix (2026-12-20)

### Movable dictation bar

- Set the X11 WM class to `steno-live` so the fallback window matches the Hyprland float/pin rule and stays a floating bar on XWayland.
- Added X11 focus tracking and handback after dragging so the destination window keeps keyboard focus on the plain X11 fallback.

## v0.7.0-beta.1 - Movable dictation bar (2026-12-20)

### Movable dictation bar

- Added a six-dot drag grip on the top row. Dragging moves the bar without changing its layout or content.
- The saved top-left position persists across restarts in `$XDG_DATA_HOME/steno/bar-position.ini`, with a top-center default when no valid position exists.
- Positions clamp to the visible monitor area and recover sanely when monitor geometry changes. Dragging across monitors moves the bar to the target output.
- Added Reset position in Settings > Dictation and the `reset-position` live control command to return to top center of the current monitor.
- Hyprland layer-shell repositions with margins on the selected output. The plain Hyprland fallback moves through Hyprland IPC `MoveWindow` and hands keyboard focus back after the drag. X11 uses `gtk_window_move`.
- Added Hyprland `CursorPos` and `MoveWindow` IPC helpers, plus tests for both dialects.

## v0.6.1-beta.1 - Close button hover fix (2026-12-20)

### Styling

- Fixed the close button turning into a bright white square on hover in the Flatpak/Adwaita GTK theme.
- The quit button now explicitly clears theme background images, borders and shadows in normal, hover, active, checked and focus states.

## v0.6.0-beta.1 - Native bar, history, summaries, Linux portability (2026-12-20)

### Native dictation bar

- Replaced the Wails/WebKit dictation bar with a standalone GTK3 `steno-live` bar on the Wails-free `panel/bar` controller.
- Host Hyprland uses a layer-shell surface with keyboard mode `NONE`. Flatpak on Hyprland and X11 use the plain GTK window fallback because Hyprland hides layer-shell from Wayland security-context clients.
- Added the native dark bar UI with status dot, waveform, timer, square close button, live transcript word reveal, compact-to-capped expansion and auto-scroll that respects manual scrolling.
- Removed scripted preview overlap and duplicate words.
- Fixed a long-transcript crash caused by a non-terminated word array once dictation passed the 64-word allocation boundary.
- Fixed the bottom row click-through bug on Hyprland: the static rule no longer uses `no_focus`, which excluded the bar from input hit testing. It now uses `no_initial_focus`, `no_follow_mouse`, `focus_on_activate = false` and `suppress_event`, so the close button and bar controls receive clicks.
- Bundled `gtk-layer-shell` in the Flatpak manifest and updated the Flatpak bar fallback.

### Dictation History

- Added Dictation History with `off`, `local` and `cloud` modes. Completed dictations save after cleanup and before delivery.
- Default is local SQLite history with search, detail view, copy, delete, raw/cleaned toggle when texts differ and a pending state for cloud fallback rows.
- Cloud mode tries the cloud sink first and falls back to a local pending row when unavailable.

### Meeting summaries and cleanup

- Added on-demand meeting summaries saved in SQLite, either from the start or since the last saved summary, with multiple summaries per meeting.
- Saved meeting notes are highlighted on the completed meeting detail.
- Added Professional and Natural cleanup styles. Prompts avoid em dashes, preserve wording in Natural mode and omit empty note/action sections.
- Added failure-path tests for meeting transcription and cleanup.

### Dashboard and exports

- Dashboard now behaves as a normal tiled window on Hyprland. Only the dictation bar and compact meeting bar retain float/pin rules.
- Meeting exports use the XDG desktop portal file chooser, removing the need for broad home directory access in Flatpak.
- Settings anchor navigation stays highlighted after clicks, and the AI cleanup toggle applies immediately.
- Meeting export supports Markdown and plain text.

### Linux portability

- Added runtime hotkey backends: Hyprland IPC first, X11 `XGrabKey` on X11, and the Global Shortcuts portal on non-Hyprland Wayland.
- Added paste backends: X11 XTEST via `xgb`, Remote Desktop portal keyboard injection on non-Hyprland Wayland, Hyprland IPC and uinput on Hyprland, plus `wtype` fallback.
- Settings > Dictation shows the active hotkey backend, and Apply reports the backend or error detail.
- Platform detection reports the hotkey backend and desktop session details.
- Added fake D-Bus portal tests and X11 tests. Real X11 and non-Hyprland Wayland desktop verification is still pending before the portability issue is closed.

### Config and cleanup

- Added `config/config.schema.json` with a reflection sync test, `STENO__SECTION__KEY` environment overrides and validation for the new settings.
- Removed dormant daemon, portal hotkey, record child flow and Wails layer-shell code.
- Deferred auto-school Ingest v2 and auth to the dedicated later milestone. Core dictation, meetings, history, cleanup and notes do not depend on auto-school.

## v0.5.0-beta.1 - Tray, meet bar and call detection (2026-12-19)

See the GitHub release notes for the previous beta.
