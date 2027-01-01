# steno - agent handbook

> Local speech-to-text for dictation and meetings; works in the auto-school
> ecosystem as **auto-school-recorder v2** (capture + Ingest v2 successor).
> Go, MIT, all major OSes are supported targets (Linux ships first-class
> first). This file is the living handoff doc - update it when state
> changes. Design rationale, personas, contracts and phasing live in
> [DESIGN.md](DESIGN.md); read it before making architectural choices.

Work tracking lives in GitHub issues and the org project board:
https://github.com/orgs/aerosol-dev/projects/2 (Board + Table views,
Status + Priority). Keep this file as architecture and current-state handoff,
not task status.

Work tracking rules:
- Every active issue has exactly one `kind:*` label (`kind:task` or
  `kind:enhancement`) and at least one `os:*` label (`os:linux`,
  `os:windows`, `os:macos`).
- `Priority` is impact based: P0 critical break, data loss or core flow
  blocked, P1 major daily impact or release blocker, P2 meaningful friction
  or committed feature, P3 polish, convenience or unscoped.
- Status values: Backlog, Next, In Progress, Review, Done, Parked.
- Parked issues keep `kind:*`, get no `os:*` label and no priority until
  scoped.
- Epics are allowed in Backlog and Next. Before work moves to In Progress,
  split the epic into concrete linked sub-issues.
- Agents must stop and flag the issue when `kind:*`, `os:*`, priority, or
  the epic split is missing.

## House style (binding)

- **No em dashes.** Never use the em dash character (U+2014) in comments,
  docs, UI copy, log lines or error strings. Use a comma, colon,
  parentheses, or a plain hyphen (` - `).
- **No semicolons for lists.** Separate list items in prose, comments, UI
  copy and docs with commas or slashes, or use bullets. Semicolons in code
  syntax are fine. The freedesktop `.desktop` `Categories=` and
  `Keywords=` values are machine list syntax required by the spec, so
  they are exempt.
- **Minimal UI copy.** Use only enough words to understand the action or
  state. The UI itself (color, badges, progress, layout, icons) carries the
  rest, so prefer short labels over explanatory sentences.

## Docs index - the source of truth, read these first

| Doc | What it holds |
| --- | --- |
| [DESIGN.md](DESIGN.md) | Identity/personas (Personal + Managed), platform matrix, architecture, flows (dictation, meetings, AI layer), Local API, Ingest v2 contract, **phasing + acceptance**, v1 scope, decisions log (grill 2026-12-15). |
| [README.md](README.md) | What steno is, quickstart on this machine, using it, build commands. |
| [docs/dev-loop.md](docs/dev-loop.md) | `make dev` watcher (rebuilds ~1s after a `.go` save), prek hooks (`.pre-commit-config.yaml`: golangci-lint + go test). |
| [docs/platform-integration.md](docs/platform-integration.md) | Environment detection (`platform`), per-desktop hotkey setup (Hyprland auto, Cinnamon, GNOME, KDE, XFCE, generic X11, macOS, Windows), login autostart, per-OS data/model dirs, portability gaps. |
| [docs/live-preview.md](docs/live-preview.md) | Live preview internals: every constant (liveTick, min-new, overlap, stable-N), adaptive VAD (`SpeechThreshold` = max(0.002, p10(DC-removed)×2.2) capped to MinSpeechPeak, `speechSegments` spans, minVoicedFrames), HasSpeechEnergy piece/new-audio guards, tick/commit algorithm, streaming engine path and `Stop()` tail reuse with full VAD fallback, failure modes table (Yeah/Thank you/Продолжение hallucinations, duplicate preview, commit-boundary fragment), diagnostics (`STENO_TICK_LOG`, `STENO_SAVE_AUDIO`, wav replay), test list. |
| [docs/research/overlay-dictation-architecture.md](docs/research/overlay-dictation-architecture.md) | Survey of hyprwhspr / whisper-overlay / OpenHyprWhisper / SwayOSD: resident daemon + resident overlay, layer-shell overlays, delivery ladder, FIFO/socket IPC, hotkey patterns. Recommended architecture for steno. |
| [docs/research/cf-ai-gateway-notes.md](docs/research/cf-ai-gateway-notes.md) | Cloudflare AI Gateway endpoints/auth/caching. When it wins (managed flow) vs direct provider (latency-sensitive dictation). Read before touching AI routing. |
| [docs/ai-providers.md](docs/ai-providers.md) | Cleanup provider presets, Cloudflare model search and gateway header, provider matrix and native protocol gaps. |
| [docs/dictionary.md](docs/dictionary.md) | Personal dictionary config, cleanup prompt terms, deterministic whole-word replacement, History raw vs cleaned behavior and the history-based suggestion scan. |
| [docs/research/go-speech-standards-cheatsheet.md](docs/research/go-speech-standards-cheatsheet.md) | Layout/config/logging/cgo/testing conventions from peer Go speech projects. |
| [docs/plan-hyprland-ipc.md](docs/plan-hyprland-ipc.md) | Ordered plan and status: Hyprland IPC client design (verified 0.57.2 socket protocol, package API, dialect handling, migration map), Phase 1 packaging prep and Flatpak implementation notes, Windows phases. |
| [packaging/flatpak/README.md](packaging/flatpak/README.md) | Flatpak build, run and Hyprland setup steps for `dev.aerosol.Steno`. |
| [docs/meetings.md](docs/meetings.md) | Phase 2 meetings: local-first SQLite store schema, dual capture + system audio selection, final-pass chunked Parakeet ASR, auto-school auth/Ingest v2 seam (later), next steps. |
| [docs/plan-onboarding.md](docs/plan-onboarding.md) | First-run walkthrough scope: guided card tour, model download step, target ring, replay from the sidebar `?`, state file and acceptance phases. |
| [docs/plan-calendar.md](docs/plan-calendar.md) | Calendar integration scope: ICS sync limits, adaptive polling, multiple sources, storage, UI and first slice acceptance. |
| [docs/plan-theme.md](docs/plan-theme.md) | System default and light mode scope: token roles, auto-school-inspired light palette, theme setting, affected windows and acceptance phases. |
| [docs/history.md](docs/history.md) | Dictation History: save timing, raw versus cleaned text, off/local/cloud modes with pending fallback, store schema/queries, History UI, dashboard bindings and tests. |
| [docs/research/flatpak-packaging.md](docs/research/flatpak-packaging.md) | Flatpak packaging research: what to bundle (engines, wl-clipboard, libsecret, model), sandbox facts (`/dev/uinput`, `xdg-run/hypr`, network, autostart), proposed manifest/finish-args, three integration decisions. |
| [docs/research/windows-port.md](docs/research/windows-port.md) | Windows port research: current stub audit, Win32 facades (WASAPI, RegisterHotKey, clipboard/SendInput, Credential Manager, Run key, named pipe), engine DLL builds, Wails packaging and phasing. |
| [docs/plan-windows-port.md](docs/plan-windows-port.md) | Windows 11 port plan: one source tree with Windows-tag facades, separate `panel/winbar` Wails bar, Windows CI runner, engine DLLs, MSI via WiX, phasing and Linux build guardrails. |
| [docs/windows-testing.md](docs/windows-testing.md) | Windows 11 beta install steps, data paths, manual test checklist (dictation, cleanup, dictionary, history, meetings, tray, upgrade) and known limits. |
| [third_party/PIN.md](third_party/PIN.md) | Vendored toolchain (transcribe.cpp + whisper.cpp / legacy parakeet), versions, model catalog, rebuild commands. |
| Ingest v2 (external) | `auto-school/docs/planning/recorder-decoupling-plan.md` §3, `auto-school-recorder/README.md` (repo family at `/mnt/dev/Repos/`). |

## Status (2026-12-22)

**Dashboard UI overhaul (`#72` to `#80`).** Dashboard uses flatter hairline
panels, smaller radii and shared tokens (`panel/dashboard/frontend/dist/style.css`),
with quieter navigation, compact mono metadata and focus-visible rings.
Settings is split into focused panes (AI cleanup, Dictation, Dictionary,
History, Meetings, Advanced with Danger zone inside Advanced), using row
controls and auto-saved toggles/selects (`SetCleanupOptions`,
`SetCleanupProvider`, `SetKeepBarVisibleWhenIdle`). Provider config and stored key
removal stay explicit. Home is a dictation readiness screen with model,
microphone and optional AI cleanup state, a first-run checklist and recent
dictation/meeting links (`Home()` in `panel/dashboard/home.go`). History and
Meetings use responsive split list/detail layouts. Dictation and meeting
bars use Ready/Loading/Listening/Processing/Saved/Error states with flat
state blocks and static idle waves. The resident bar is hidden at rest by
default. `dictation.keep_bar_visible_when_idle` is opt-in for keeping it
visible at rest. Linux and Windows dictation bars share the same state
colors, phase chips, grip dots, waveform and transcript styles. The
Soon/Agents placeholder is removed.

**Streaming engine + model catalog upgraded.** Parakeet GGUF models now run
through `transcribe.cpp` (`sys/transcribe`, bundled `libsteno-transcribe`)
in the ASR worker. Settings > Dictation has a model catalog with Auto
(English uses Parakeet Unified English 0.6B, other languages use Parakeet v3
0.6B), per-model Download/Delete, size/language/streaming hints and installed
state. Unified English streams committed text with balanced 7-frame chunk +
right context (1.12s lookahead); the bar renders committed words normal and
tentative words dim italic (`live` event map `{confirmed, partial}`). The
legacy `.bin` Parakeet v3 from `sys/parakeet` stays as the auto fallback when
the catalog GGUF is not downloaded yet, and `whispercpp` stays optional.
Parakeet v3 GGUF is non-streaming and uses the rolling live loop. Rolling
live preview now caps the re-decode window to 6s, and `Stop()` reuses the
committed preview text and decodes only the uncommitted tail (1s overlap)
with a full VAD-pass fallback if the tail fails or misses fresh speech.
Streaming finalization has the same full-pass fallback on error or empty
output over speech. VAD now removes DC per frame, lowers the absolute floor
to 0.002, and Windows capture adds a per-channel DC blocker before AGC and
downmix. Flatpak, Linux dev, and Windows builds include transcribe.cpp.
**Acceptance failure paths verified (2026-12-19)**: missing model and
meeting retry keep failed status + audio, ASR worker failure falls back to
CPU, LLM timeout and cleanup/notes failures preserve raw transcripts, stale
completed-meeting WAVs are removed, and restart recovery marks leftover
recording sessions failed with audio kept (tests in
`panel/dashboard/meeting_failure_test.go`, `llm/llm_test.go`,
`asrworker/engine_test.go`, `meetings/persist_test.go`). Meeting trial and
saved detail/retry confirmed live. Prompt tuning live-confirmed with
Professional and Natural styles. Full-day dictation trial is deferred until
normal use provides representative sessions.

**Phase 2 (meetings) - capture, final-pass chunked Parakeet ASR, and
dashboard persistence working.**
`steno meet capture -duration 5s -title "Test"` records the mic (`me`) and
system loopback (`other`, default sink monitor or `meetings.system_audio_device`)
to two 16 kHz WAVs under the per-OS data dir, writes a `sessions` row in
`<data dir>/steno.db`, then runs final-pass chunked ASR over both channels:
shared `vad/` speech spans, 10s windows with 1s overlap, Parakeet decode,
overlap-word dedupe, low-energy guard `vad.HasSpeechEnergy` (requires
160ms above `vad.MinSpeechPeak=0.02`; ambient noise was decoded as "Yeah."
without it), and transactional
`store.ReplaceSegments`. One engine for all ASR: default `asr.dictation` and
`asr.meetings` are both `parakeet` (whispercpp stays optional/legacy).
System output device selectable in Settings > Meetings
(`meetings.system_audio_device`, empty = default output monitor; monitor
capture converts `<sink>.monitor` to `pw-record --target <sink>
--properties stream.capture.sink=true`, with `parec` only as fallback when
pw-record is absent). Verified live on host: dual WAVs, session row, system
channel transcript written to store; silent null-sink + mic run produced 0
segments. Dashboard sidebar Meetings page now records and persists local
meetings: Start meeting creates a `recording` row and streams both WAVs to
disk via `audio.WAVWriter` while showing per-channel RMS meters
(`meeting-level`) and an incremental provisional live pass at
`meetings.live_preview_ms` (`meetings.LiveChannel`); Stop & save finalizes
audio, reuses committed live chunks and decodes only the remaining tail
(`LiveChannel.Finalize`, full pass fallback), and shows the saved meeting
with transcript timeline, retry transcription and delete. Mute mic toggle
only silences steno (zeros keep alignment), optional mute-by-default. Live preview uses the same chronological
timeline style. Clear state badge/progress bar (`meeting-progress` stages
stopping, transcribing, cleanup) and sidebar recording dot. Temporary WAVs
are deleted after final transcription succeeds; failed transcription keeps
them for retry. Microphone and system audio are both selectable in
Settings > Meetings. Live cleanup and notes are implemented. Optional
auto-school Ingest v2 and auth are intentionally deferred to a later
milestone (`#5`, `#6`); core capture, transcription, meetings, history and
cleanup do not depend on auto-school. Local-first is the rule:
capture/transcription never require network or login. See
[docs/meetings.md](docs/meetings.md).

**Phase 1 (dictation) WORKING - the steno app owns the resident bar.**
Daily install is **Flatpak only** (`dev.aerosol.Steno`, the only
launcher entry). Host `steno-dashboard` binaries are dev-only now; host
`steno hotkey --install` writes only the Hyprland overlay window-rule
block (dictation bar + meeting bar; the dashboard is a normal tiled
window) and removes legacy host launcher/icon/autostart files. Re-running
it removes old managed dashboard float rules from existing installs.
Login autostart is the Flatpak: `~/.config/autostart/dev.aerosol.Steno.desktop` runs
`flatpak run dev.aerosol.Steno` (or the optional Hyprland autostart
line copied from Settings). The Flatpak id migrated from
`org.autoschool.Steno` to `dev.aerosol.Steno`; `packaging/flatpak/migrate-app-id.sh`
copies old config, SQLite meetings and models, rewrites config paths and moves
the autostart entry before first launch. Opening the app warms the resident bar
(`steno-live`) hidden (model loaded, socket up). Closing the app stops the
bar. The bar never runs standalone; bar ✕ cancels a session or hides the
bar while the resident and hotkey stay active (Home stays on). Only the
dashboard resident switch or quitting the app stops the bar.
Hotkey SUPER+SHIFT+D opens dictation while the
app is running: `steno record` sends `livecontrol.SendToggle` over
`$XDG_RUNTIME_DIR/steno/live.sock`, and does nothing when the app is not
running. The Hyprland autostart block is retired (installer strips legacy
copies). steno-live.desktop is hidden as a portal helper inside Flatpak,
steno.svg is the icon, bar window rule float+pin without no_focus
(no_focus makes Hyprland click-through; uses no_initial_focus, no_follow_mouse, focus_on_activate=false, suppress_event).
The bar is movable from its six-dot grip on the top row. Plain GTK windows
(the Flatpak path) use the compositor's native interactive move
(`gtk_window_begin_move_drag`, `xdg_toplevel.move` on Wayland,
`_NET_WM_MOVERESIZE` on X11), so the compositor owns the pointer grab and
cursor. Plain windows never write a position back while visible: Hyprland
geometry is read-only polled while visible and the final clamped position is
saved when it settles. While a native drag is active the bar is marked
`no_focus` before the move request so Hyprland cannot steal keyboard focus on
press or release, and focus handback on Hyprland temporarily disables
`cursor:no_warps` so the focus dispatcher never warps the pointer. Host
layer-shell surfaces cannot use a native move;
they use the fallback grab (`gtk_grab_add`), coalesced frame tick
(`drag_tick_cb`) and global pointer coordinates (Hyprland `cursorpos`, X11
root coords). Layer-shell persists the top-left position in
`$XDG_DATA_HOME/steno/bar-position.ini`. On Wayland desktops without a
geometry query the compositor owns placement, so no position is saved or
restored there.
On show the bar selects the focused monitor from Hyprland
(`goBarUIFocusOrigin`, monitor geometry match). A saved position is restored
only when it belongs to that focused monitor, otherwise the bar opens top
center 100 px below the top of that monitor. Layer-shell uses top/left anchors with margins and exclusive
zone -1 so coordinates map directly to the monitor. Plain fallback moves the
window through Hyprland `MoveWindow` on Hyprland or `gtk_window_move` on X11
only for show, monitor changes and reset, never during or after a drag.
Settings > Dictation has Reset position or `livecontrol.SendResetPosition`
which returns to top center 100 px below the top of the current monitor. On the plain Hyprland
fallback a drag click can focus the bar; focus is handed back once the
position settles.

- **Live preview**:
  - Streaming models (Parakeet Unified English): `StreamSession.Feed` gets
    capture chunks and returns committed/tentative text from transcribe.cpp's
    buffered stream (560ms chunk + 560ms right context = 1.12s lookahead).
    Bar renders committed normal, tentative dim italic via `live` event
    `{confirmed, partial}`. `Finalize` returns the stream transcript; errors
    or empty output over speech fall back to `live.FinalText` over the full
    recording.
  - Rolling models (Parakeet v3 etc, `live/`): ticks 200ms, min-new 0.15s,
    stable-2 commit, 6s window cap, word-by-word UI reveal. VAD is adaptive:
    threshold = max(0.002, p10(DC-removed frame RMS over last 10s) × 2.2),
    capped to `vad.MinSpeechPeak` (0.020) when the measured floor is at or
    below it (`vad.SpeechThreshold`). Speech pieces trimmed (speechSegments:
    160ms pad, 500ms merge gap, >=8 voiced frames or dropped as noise blip)
    in ticks and final decode, and each piece skipped unless
    `vad.HasSpeechEnergy` (160ms above 0.020). After a confirmed sentence,
    new audio after `confirmedBytes` must have speech energy before decode,
    preventing overlap-only "Yeah." appends. Commit boundary = end of last
    speech piece. Overlap strip normalized (up to 12 words, plural-tolerant).
    Onset blip guard for lone first words. `Stop()` reuses committed text and
    decodes only the tail from `confirmedBytes - 1s`; any tail error, empty
    decode with fresh speech, or missing prefix falls back to the full VAD
    pass (`live.FinalText`). First preview ~0.2-0.5s (rolling) or ~1.1s
    lookahead (streaming). Details + failure modes:
    [docs/live-preview.md](docs/live-preview.md).
- **Dashboard + Settings**: one desktop app - `steno-dashboard`
  (launcher "steno", `make dashboard`): sidebar modules Home (dictation
  readiness and recent activity), History, Meetings, Settings (expands to
  focused panes AI cleanup, Dictation, Dictionary, History, Meetings,
  Advanced with Danger zone inside Advanced). History uses a responsive
  split layout: search and list on the left, reader on the right with raw
  versus cleaned toggle only when they differ, copy, two-click delete and
  Copy last, with pending cloud badge on fallback rows. Completed dictations
  save after cleanup and before delivery (`panel/bar/session.go`
  `saveDictationHistory`); empty or cancelled sessions are skipped. History
  modes: `off`, `local` default, `cloud` stub with pending local fallback.
  Active Meetings page records + saves sessions: title, Start
  meeting / Stop & save, per-channel activity meters (`meeting-level`),
  live chronological timeline (`meeting-live`, incremental
  `meetings.LiveChannel` every ~2s), saved meetings list, detail view with
  transcript timeline + retry/delete. Temporary WAVs are removed after
  transcription succeeds; failed transcription keeps them for retry.
  Closing the dashboard hides it to the system tray (`steno/tray`,
  StatusNotifierItem + DBusMenu). Left-click tray restores the dashboard.
  The tray menu has Open steno and Quit steno. If a meeting is recording,
  the compact `steno-meetbar` window appears while the dashboard is hidden,
  owned by the dashboard, and closing the bar keeps capture alive. Stop &
  save from the bar closes it, restores the dashboard, and the dashboard
  runs save, transcription, cleanup and notes. Bar commands use private
  `$XDG_RUNTIME_DIR/steno/meetbar.sock`: `status`, `set-mic-muted`, `stop`,
  `show-dashboard`.
  Home shows dictation readiness: resident status pill and on/off toggle,
  hotkey keycaps, "Open dictation bar" button, model/microphone/AI cleanup
  state, a first-run checklist when setup is missing, and recent dictation
  and meeting links. A guided walkthrough auto-opens once from
  `frontend/dist/tour.js` (state in `<data dir>/onboarding.json`), highlights
  the relevant element on the right page or settings pane, offers a model
  download when dictation has no model yet, and is replayable from the `?`
  button in the sidebar footer. Back and Next both work. Escape
  saves the step and the next launch resumes there. Skip stops auto-opening. Settings panes use row controls and auto-save
  toggles/selects with quiet status. AI cleanup (toggle saves enabled
  immediately, style
  Professional/Natural/Super casual default Professional; Summarize as
  bullets toggle with a visible amber warning box (lossy, dictation only,
  no meeting cleanup); Provider section shows only actual `llm[]` profiles
  plus "+ Add provider..." and a disabled "No provider configured" placeholder
  when none is selected; there is no implicit `cleanup` profile. A collapsed
  summary line and Edit/Done editor hold an always-editable provider name,
  Base URL, model dropdown fetched from `GET {url}/models` with editable
  fallback, keyring API key and Remove stored key; new providers require an
  explicit name and URL; Save persists the selected/edited provider as
  `cleanup.profile`, creates a new `llm[]` entry when named and supports
  renaming an existing provider (moving its keyring key when present);
  enabling cleanup requires a selected provider with URL and model; provider
  summary uses plain lines without middle-dot separators;
  Test cleanup uses current unsaved form values, style, bullet toggle and
  edits from the open provider form),
  Dictation (hotkey per
  environment with Apply on Hyprland, language, catalog model picker with
  Auto default, per-model Download/Delete and installed state),
  Dictionary (add/edit/remove terms
  and comma-separated misheard variants, saved via SaveDictionary, plus a
  history scan that suggests entries from raw versus cleaned corrections
  without saving them),
  History (save mode: Off, On this
  device, Cloud stub with pending local fallback), Advanced (engine command, whisper
  model path, debug, finalize decode select), Danger zone ("Change only to
  fix a problem": paste delay 0-2000 default 200, noise filter 1-6
  default 2.2, live preview interval blank/auto = 1000 GPU / 2000 CPU,
  explicit 500-10000 with info tooltip, reset buttons). Config.json stays canonical, per-card Save
  validates via `config.Save`, model/language change restarts the resident.
  When cleanup is enabled the panel runs the final transcript through
  `llm.Clean`; raw text is the fallback. Key resolution: profile `key_env`
  env first, then keyring account `llm:<profile>`.
- **Delivery**: clipboard-ONLY (letter-typing retired after a held
  SUPER+SHIFT + synthetic letters fired Hyprland binds = session logout).
  In-process Wails/GTK clipboard (`runtime.ClipboardGetText/SetText`, no
  `wl-copy`/`wl-paste` subprocess: wl-clipboard 2.3 creates a transient
  Hyprland toplevel that flickers focus/tiling) → **200ms grace**
  (`STENO_GRACE_MS` env override) → one uinput ctrl+v chord (terminal classes
  get ctrl+shift+v) → clipboard restore via GTK + cliphist delete after 10s.
  uinput chord is the only primary transport (compositor
  `hl.dsp.send_shortcut` and wtype are fallbacks only when uinput fails;
  running them after uinput pasted twice).
- **Engine**: Parakeet GGUF models run through transcribe.cpp in
  `steno-asr-worker` (Vulkan GPU with automatic CPU fallback; GUI never loads
  Vulkan). Parakeet Unified English is the streaming model for English,
  Parakeet v3 GGUF is batch multilingual, and legacy Parakeet `.bin` models
  use `sys/parakeet` through the same worker. In-process CPU is the
  worker-failure fallback. Model preloaded when the app opens the resident.

- **Platform detection** (`steno/platform`): `Detect()` returns OS,
  session, desktop, canAutoHotkey, hotkeyBackend, hotkeyNote and Flatpak
  info. Hotkey names map per OS via `HotkeyDisplay` (SUPER / WIN / CMD).
- **Non-Hyprland Linux backends** (`#8`): runtime hotkey selection prefers
  Hyprland IPC, uses X11 `XGrabKey` on X11, and Global Shortcuts portal
  on other Wayland desktops; paste chord uses Hyprland IPC (Hyprland),
  XTEST (X11) or Remote Desktop portal (`NotifyKeyboardKeysym`) on
  non-Hyprland Wayland. Settings Apply reports the selected backend or
  clear error. Selection logic has fake unit tests; live matrix is
  documented in `docs/platform-integration.md` and
  `packaging/flatpak/README.md` (non-Hyprland rows pending live runs).
- **Panel diagnostics**: `$XDG_RUNTIME_DIR/steno/live.log` - every stage
  incl. `first live update at +Xms`, `delivered ok`, `FAIL:`.
- **Removed dormant paths** (`#14`): `cmd/stenod`, `internal/daemon`,
  `daemonclient`, `deploy/stenod.service`, `internal/record` lockfile/child
  flow, `steno record --child`, direct signal 36 finish fallback,
  `STENO_PORTAL_HOTKEY`/portal hotkey client, and the Wails gtk-layer-shell
  binding were deleted. The bar uses a plain Wails window with the runtime
  and native GTK layer-shell/plain-window fallback in `panel/livebar/`.

**Known rough edges**: filler words ("um", "uh") survive in transcripts
(LLM cleanup optional), one-word preview hallucinations can still flash
at speech onset, the window is fixed size (no expand-down, Wayland forbids
client geometry on plain GTK3 windows).

## Plan

Per [DESIGN.md](DESIGN.md) Phasing & acceptance:

- **Phase 1 - dictation**: hotkey + VAD + local Parakeet + paste + one
  cleanup profile + history. Acceptance: replace hyprwhspr for a full day.
  *Done* (cleanup profile, settings UI, history, app lifecycle and platform
  detection landed 2026-12-18).
- **Dashboard modules**: Home, History, Meetings and Settings are live. The
  shared SQLite session store (`sessions` + `segments` + `summaries`)
  serves meetings and completed dictations as single-channel `me` sessions.
  History has off/local/cloud-stub settings and pending fallback rows for
  future cloud sync. Next module: Agents.
- **Phase 2 - meetings → auto-school**: capture + final-pass chunked
  Parakeet ASR into channel-labelled segments working (`store/`, `vad/`,
  `meetings/`, `steno meet capture` / `meet transcribe`), Settings >
  Meetings mic/system device pickers, and the Meetings dashboard page with
  streaming-to-disk capture, live timeline preview, saved list/detail,
  retry and delete; WAVs are deleted after transcription succeeds (see
  [docs/meetings.md](docs/meetings.md)); live cleanup and notes are in.
  Optional outbound Ingest v2 (`POST /api/ingest/session`), resumable
  `pending-uploads.jsonl` queue and auto-school auth seam are deferred to
  a later milestone (`#5`, `#6`); core steno and meetings do not depend on
  auto-school, and capture/ASR never require login/network. Recorder v1
  stays untouched.
- **Phase 3 - live + polish**: SSE transcript → panel, notes profiles,
  MCP server, layer-shell overlay (standalone GTK), macOS/Windows facades.
- **Roadmap**: managed persona (admin-configured, CF AI Gateway,
  credit-metered), Teams auto-join stays on recorder v1.

## Config

- **File**: `~/.config/steno/config.json` - package `steno/config`
  (`config/`, moved out of `internal/` so the panel/settings apps can
  import it; `Load`, `Save`, `Validate`): Defaults → file overlay →
  `STENO__SECTION__KEY` scalar env overrides (case-insensitive JSON names,
  unknown fields/array overrides/malformed values fail). A **missing file is
  fine** (defaults apply), a **malformed file is an error** (typos must not
  silently no-op). Schema is `config/config.schema.json`; `config.schema_test.go`
  reflects the Go structs and fails on drift. `Config.Schema` (`$schema`)
  is preserved for IDE completion.
  `Validate()` enforces invariants (engine command needs `{{.file}}`,
  asr.mode local|cloud, engines parakeet|whispercpp|cloud, sample_rate
  16000, delivery.grace_ms 0-2000, asr.vad_sensitivity 1-6, LLM profile
  names unique + URL ends `/v1`; `cleanup.profile` is empty until a provider
  is configured, existing explicit `cleanup` profiles still work).
- **Keys** (`config/config.go`): `debug`, `hotkey`, `language`,
  `model_path` (whispercpp path), `sample_rate` (fixed, hidden),
  `dictionary[]` {term,variants} (personal names/acronyms/jargon; prompt
  guidance plus deterministic whole-word replacement in final dictation),
  `llm[]` {name,url,model,key_env,headers,key_optional} (key_optional marks keyless
  local providers such as Ollama or LM Studio; loopback URLs imply it too, so
  meeting cleanup, notes and dictation cleanup run without an API key), `cleanup.{enabled,profile,style,
  summarize_bullets}` (LLM cleanup pass, profile names an actual `llm[]`
  entry and is empty until one is added; style `professional` default,
  `natural` or `super_casual`; `summarize_bullets` default false,
  dictation-only lossy bullet summary),
  `engine.command` (cli bridge, `{{.file}}` placeholder, split on spaces,
  no shell), `history.mode` (off|local|cloud, default local; Settings >
  History), `asr.{mode,dictation,meetings,device,model,parakeet_model_path,
  vad_sensitivity,finalize}` (asr.finalize batch|stream default batch:
  stop-time decode for streaming dictation, batch re-decodes the whole
  recording with full context, stream reuses preview text and decodes the
  tail), (the asr.mode UI stub was removed; dictation/meetings both default parakeet, whispercpp valid for
  comparison, asr.device auto|gpu|cpu default auto as fallback,
  asr.dictation_device + asr.meetings_device overrides; Settings >
  Dictation / Meetings Device selects; asr.model defaults auto, choosing
  `parakeet-unified-en-0.6b` for English or `parakeet-tdt-0.6b-v3` for other
  languages),
  `meetings.{microphone_device,system_audio_device}` (both
  empty = system defaults; Settings > Meetings pickers from `pactl -f json
  list sources` / `list sinks`, host + Flatpak),
  `meetings.mic_muted_by_default`, `meetings.auto_detect` (default false,
  Settings > Meetings toggle), `meetings.live_preview_ms` (0 =
  auto: GPU 1000 / CPU 2000; explicit 500-10000; Danger zone setting with
  info tooltip),
  `meetings.cleanup_enabled`, `meetings.notes_enabled` (both opt-in,
  reuse Cleanup LLM profile), `dictation.hold_to_talk` (default false, Hyprland only: hold the
  hotkey to dictate, release to stop, tap for hands-free, press again to
  stop; binds press and release runtime binds, Windows needs a keyboard
  hook as a follow-up), `meetings.calendar_prompt` (default true,
  Settings > Meetings toggle: ping with a start-meeting prompt when a
  calendar event begins, once per event, suppressed while recording or
  while a detected-call prompt shows), `dictation.keep_bar_visible_when_idle` (default
  false, bar hides at rest, opt-in visible-at-rest setting in Settings >
  Dictation), `delivery.grace_ms`. Removed dead keys: `daemon`,
  `asr.deliver`, `asr.overlay` (old files load fine, dropped on next
  save). `asr.parakeet_model_path` is the legacy `.bin` path and the auto
  fallback when the catalog GGUF is not installed.
- **LLM cleanup (BYOK)**: when `cleanup.enabled`, the final transcript is
  sent to the profile's OpenAI-compatible `/chat/completions` (package
  `steno/llm`). Dictation cleanup is bounded to 30 seconds and can be
  cancelled through the session cancel path; meetings use a 5 minute cap
  and Settings test cleanup 30 seconds. `cleanup.style`
  defaults to `professional` (clear professional prose, may expand slang
  like "gonna" to "going to"), `natural` (keep wording/contractions) or
  `super_casual` (relaxed conversational tone, lowercase sentence starts and
  most wording, proper nouns/acronyms preserved, no invented slang). All
  prompts remove fillers/stutters, fix clear homophones and forbid em dashes
  (U+2014), stripping `thinking` blocks; requests send the
  `x-opencode-session` header for the opencode gateway. When
  `cleanup.summarize_bullets` is on, dictation uses `llm.CleanBullets`
  instead, outputting short `- ` bullet points; the Settings UI shows an
  amber warning box that it rewrites into a summary and may drop details.
  Bullet summary is dictation-only: meeting cleanup and notes stay separate.
  Any cleanup failure, timeout or cancellation delivers the RAW transcript,
  logs the full error and shows a short notification (`AI cleanup failed:
  API key rejected (401). Raw transcript pasted.` and similar; `llm.HTTPError`
  and `llm.DescribeError` map 400/401/403/404/429/5xx, network and timeout
  failures). Meeting cleanup and notes notices include the friendly reason.
  Live preview is never cleaned. Meeting cleanup uses the same style; meeting
  notes and live summaries omit empty sections and placeholders such as
  "None" / "No action items" after generation via `trimEmptyNoteSections`. API key resolution at use time: profile's
  `key_env` env var first, then the OS keyring (package `steno/secrets`,
  Linux = libsecret via `secret-tool`, attributes `service=steno
  account=llm:<profile>`). The dashboard writes it to the keyring only,
  never into config/logs.
- **Runtime knobs**: diagnostics stay env-only: `STENO_TICK_LOG`,
  `STENO_SAVE_AUDIO`. `STENO_GRACE_MS` env still
  overrides `delivery.grace_ms`. `STENO_CHORD=auto|uinput|compositor`
  selects the paste chord transport.
- **Module seam**: `panel/` is its own Go module (`go.work` workspace,
  import path `steno/panel` - allowed to import `steno/...` incl.
  `internal/*` by the internal-prefix rule). Shared code: `steno` root
  interfaces, `config`, `llm`, `secrets`, `live`, `livecontrol`, `paste`,
  `hyprland`, `platform`, `uinput`, `audio`, `engine/*`, `sys/*`. `steno-live` now reads config
  at startup for parakeet model path + language, per finalize for
  cleanup and grace, per session for VAD sensitivity. `-model` and
  `-language` flags override config.
- **Config contract**: shipped `config/config.schema.json` (draft 2020-12)
  and reflection sync test (`config/schema_test.go`) are in place; nested
  `STENO__SECTION__KEY` env overrides are wired in `config.Load`
  (`config/env_test.go`). Removed legacy keys remain ignored on load and
  dropped on save.
- **Secrets** (LLM keys, ingest token) resolve from the OS keyring
  (`steno/secrets`) / env (`key_env`); never write secret values into
  config or logs. Linux keyring = gnome-keyring via `secret-tool`.
- Data dir is per OS (`config.DefaultDataDir`): Linux
  `$XDG_DATA_HOME/steno` (fallback `~/.local/share/steno`), macOS
  Application Support, Windows `%AppData%`. Dictation models live in
  `<data dir>/models`. Runtime state in `$XDG_RUNTIME_DIR/steno` (Linux).

## Layout & contracts that matter

- `steno.go` root package = **interfaces only** (`Transcriber`, `Engine`).
  Engines in `engine/<name>/` call `sys/` bindings only.
- **All cgo lives in `sys/{whispercpp,parakeet,transcribe}/`**; build via
  `make` only (it exports `CGO_CFLAGS/CGO_LDFLAGS` pointing at the vendored
  toolchain, a bare `go build` fails at link, that failure is the lesson).
- OS differences behind **build-tag facades**: per-OS files
  (`_linux.go`, `_other.go`): `audio/` (capture: pw-record/parec),
  `paste/` (focused-window queries + focus dispatch: Hyprland IPC, X11
  `_NET_ACTIVE_WINDOW`/`WM_CLASS`), `uinput/` (virtual keyboard + paste
  chord), `internal/clipboard/` (cliphist, chord transport selection:
  Hyprland/uinput/wtype, X11 XTEST, portal RemoteDesktop),
  `internal/hotkey/` (Hyprland runtime binds + window rules, runtime
  backend selection, Global Shortcuts portal), `internal/x11/` (pure-Go
  xgb XGrabKey, XTEST, active-window/focus), `internal/portalinput/`
  (Remote Desktop portal keyboard injection).
- `live/` - rolling live loop (ticks, adaptive VAD, silence gate, overlap
  strip, stable commits, tail-reuse finalize and shared full VAD fallback
  `FinalText`). Imported by panel and engines; streaming models bypass it
  with `steno.StreamingTranscriber`.
- `sys/transcribe/` - cgo wrapper over transcribe.cpp: model load with
  auto/CPU/Vulkan, GGUF offline transcription, buffered streaming sessions
  (`NewStream`, `Feed`, `Finalize`, `Cancel`, `Close`), vocabulary probing.
  Links the bundled `libsteno-transcribe` / `steno-transcribe.dll`.
- `livecontrol/` - the overlay control socket protocol (public, used by
  both `cmd/steno` and `panel`; commands start/finish/toggle/cancel,
  reset-position, quit, status).
- `tray/` - StatusNotifierItem + DBusMenu system tray item (`Start`,
  `Options`, icon pixmap): left-click Activate restores dashboard, context
  menu Open steno/Quit steno. Flatpak needs `--talk-name=org.kde.StatusNotifierWatcher`.
- `dashboardinstance/` - single-instance guard for `steno-dashboard`:
  `Claim()` owns `$XDG_RUNTIME_DIR/steno/dashboard.sock`; a second launch
  sends `show` over the socket and exits without starting Wails, so only
  one tray icon exists. Stale socket reclaimed; Linux implementation +
  tests, other OS no-op.
- `meetingdetect/` - read-only call detection package (`Result`,
  `Snapshot`, `WindowSignal`, `AudioSignal`, `Detect(ctx)`, `Classify`).
  Linux probe (`probe_linux.go`) reads Hyprland clients over IPC and
  `pw-dump` active `Stream/Input/Audio` nodes, falling back to
  `pactl -f json list source-outputs`. Excludes steno processes,
  `pw-record`/`parec` and `stream.capture.sink` monitor nodes. Classifier
  is microphone-ownership driven like OpenWhisper: native Zoom, Teams
  (including Rusty Teams `rusty-teams` / `io.github.danieldaeschle.rustyteams`),
  Discord, Slack plus browser Google Meet, Teams Web, Zoom Web. Unknown
  non-browser apps holding the mic get a generic candidate (window class
  or process name humanized, confidence 0.70; call word in title raises to
  0.80). Native call titles only use the window title when it matches
  voice/call words; otherwise Title falls back to the app label (Discord's
  text-channel window title is not a meeting name, and voice channel names
  are not scraped). Stream PIDs are not compared to own PID: Flatpak apps
  share inner PID 2, so Rusty Teams and steno collided; steno's own streams
  are filtered by binary/name. No active microphone means no detection.
  Fixtures in `meetingdetect/testdata/`.
- `meetingprompt/` - pure prompt state machine (`Machine`, `Prompt`,
  `Update`, `Observe(at, result, busy)`, `Dismiss`, `Accept`, `Reset`):
  default title `DefaultTitle(label, at)` = `<label> YYYY-MM-DD HH:MM`
  (for example `Discord 2026-12-19 12:00`), 2s stable candidate, 3s absence reset/close, 30s absent call end clears
  dismissal, busy hides without dismissing, different app prompts
  independently, accept marks same call handled. Tests use fake time.
- `notify/` - desktop notification facade with action buttons
  (`Options{Title, Body, Actions, OnAction, OnDismiss}`, `Send`, `Close`).
  Linux `notify_linux.go` talks to `org.freedesktop.Notifications` over a
  private session bus, actions `start`/`dismiss`, NotificationClosed
  reason 2 calls OnDismiss; other OS returns `ErrUnsupported`. Gated tests
  via `dbus-run-session -- env STENO_NOTIFY_TEST=1 go test ./notify`.
- `meetbar/` - compact meeting bar socket and state tracker, with a themed Wails frontend that reads `ui.theme`: `State`,
  `Tracker` (`Start`, `SetMuted`, `SetLevel`, `Stage`, `Complete`),
  `Listen`/`Call`, commands `status`, `set-mic-muted`, `stop`,
  `show-dashboard`; pure state/socket tests.
- `panel/livebar/` - standalone GTK3 layer-shell dictation bar (shipped as
  `bin/steno-live` by `make panel`): `barui.c`/`barui.h` native widgets
  (themed card, dot, phase, waveform, timer, square X, transcript tags with
  word reveal, compact-to-capped expansion and auto-scroll, six-dot drag
  handle), layer-shell on Hyprland/wlroots with plain GTK fallback, GTK
  clipboard helper and `-preview` mode. The window is a utility surface
  with skip-taskbar hints, and the phase row shows a rotating pie plus
  elapsed seconds while transcribing or cleaning. Drag clamps to monitors and saves
  `bar-position.ini` via Go exports in `export.go` (`goBarUISavePosition`,
  `goBarUIDragStart/End`, `goBarUICursorPos`, `goBarUIPlainPosition`,
  `goBarUIMovePlain`, `goBarUINativeDragLog`). `barui_post_theme` switches
  between the dark and light GTK CSS at runtime, driven by `ui.theme` and the
  `theme` livecontrol command. `barui_reset_position`
  handles `reset-position`. Plain windows use native
  `gtk_window_begin_move_drag`; Hyprland position is only polled while
  visible and saved once the position settles. Show, monitor changes and
  reset use `hyprland.MoveWindow` on Hyprland or `gtk_window_move` on X11.
  `livebar/README.md` has build/run/smoke steps. Inside
  Flatpak, Hyprland's Wayland security-context hides
  `zwlr_layer_shell_v1`, so auto mode deliberately uses the plain GTK
  fallback and keeps the `steno-live` float/pin rule (without `no_focus`, which
  breaks hit testing); the host
  binary still uses layer-shell.
- `panel/bar/` - Wails-free resident dictation controller (`Controller`,
  `UI`, `Options`): init/config/model resolve, `livecontrol` socket, capture
  via `audio.StartStream`, shared `live/` session, cleanup, history,
  clipboard delivery, focus handback helpers and preview. Position file
  helpers in `position.go` (`PositionFile`, `LoadPosition`, `SavePosition`,
  `ResetPositionFile`). Used by the standalone GTK bar; tests cover fake
  engine, fake audio stream, position persistence and fake UI via
  `controller_test.go`; `focus_test.go` moved here.
- `panel/livebar/barui.c` also embeds the GLib/Cairo UI; `panel/dashboard/`
  and `panel/meetbar/` remain Wails apps. Old Wails bar shell/frontend were
  removed in `#40`.
- `panel/meetbar/` - the `steno-meetbar` Wails window: compact 620x96
  floating bar, frontend `frontend/dist/` (recording timer, meters, mute,
  Stop & save, Open dashboard, close), thin Wails methods over
  `steno/meetbar` socket.
- `panel/dashboard/` - the **steno desktop app** (`steno-dashboard`,
  window title "steno", normal tiled window with default 1280x720 size
  and no custom Hyprland window rule, minimum size or monitor-aware
  sizing; Hyprland can float/pin/fullscreen it like any other window).
  `dashboardOptions` sets explicit large `MaxWidth`/`MaxHeight` (16384)
  because Wails Linux substitutes the startup monitor size when max bounds
  are 0, which otherwise caps move/resize/maximize/fullscreen on larger
  monitors: sidebar
  modules = Home (Dictation: resident toggle, hotkey keycaps, "Open
  dictation bar") / Meetings / Calendar (month grid, upcoming list and ICS
  source manager backed by `steno/calendar`) / History (completed dictations list/search/detail/raw
  toggle/copy/delete, Copy last) / Meetings (saved local meetings:
  streaming start/stop, live meters + timeline transcript, saved
  list/detail, retry, delete; temp WAVs removed after transcription) /
  Settings (anchor sub-nav + Cleanup, Dictation, History, Meetings,
  Advanced, Danger zone cards) / Soon placeholder Agents. Startup warms the resident
  bar hidden and Shutdown stops it (and finalizes active meeting capture);
  `State()` / `SetDictation(on)` / `OpenDictationBar()` /
  `ResetBarPosition()` (Settings > Dictation reset, sends reset-position
  when running or clears the saved position) manage the bar.
  Settings bindings: `LoadSettings()` (never returns secrets, only
  `keyStored` + env), `SaveCleanup`, `SaveDictation` (restarts bar on
  model/language change), `SaveHistory` (off/local/cloud mode),
  `SaveMeetings` (persists
  `meetings.microphone_device` + `meetings.system_audio_device`),
  `MeetingPreviewState` / `StartMeeting(title)` / `StopMeeting()` (streams
  WAVs to disk, creates recording row, incremental LiveChannel live loop
  at `meetings.live_preview_ms` emitting `meeting-live` + `meeting-progress`
  stages, Stop reuses live commits and Finalize tail; `meeting-level`
  events), `SetMeetingMicMuted(bool)` (zeros keep timeline alignment and
  live VAD skips muted mic), `ListMeetings(limit)` / `GetMeeting(id)` /
  `DeleteMeeting(id)` / `RetryMeetingTranscribe(id)` /
  `ExportMeeting(id, format)` (native save dialog; Markdown includes notes,
  summaries and transcript, text is transcript-only; `meetingExportPayload`
  loads current stored cleaned data; `meetings/export.go` formats and
  sanitizes filenames),
  `ListHistory(query, limit)` / `GetHistory(id)` / `DeleteHistory(id)`
  (`history_data.go`, rejects meeting ids in History),
  `SaveMeetingNotes(id, notes)` / `GenerateMeetingNotes(id)` (shared
  Cleanup LLM profile; opt-in `meetings.cleanup_enabled` +
  `meetings.notes_enabled` auto runs in finish save with raw fallback and
  short notice), `SummarizeMeeting(fromStart)` (on-demand live summary
  from live segments saved as `summaries` row; in-flight summary cancelled
  by Stop; final cleanup/notes unchanged);
  saved WAVs removed via `meetings.RemoveSessionAudio` after final
  transcription succeeds; Settings > Meetings has Mute microphone by
  default, LLM cleanup and Generate notes toggles;
  Tray/compact bar integration (`meeting_bar.go`): `BeforeClose` hides the
  dashboard to the system tray (fallback quit if tray unavailable) and
  calls `showMeetingBar` while recording. Tray Activate/Open restores the
  dashboard and closes the bar. Tray Quit uses explicit exit. Stop from the
  bar focuses the dashboard and hands saving to the dashboard.
  `meeting-state` and `meeting-saved` keep the dashboard page synced.
  Detection prompt (`meeting_detect.go`): `syncMeetingWatcher` starts a 2s
  `meetingdetect.Detect` poll when `meetings.auto_detect` is on,
  `meetingprompt.Machine` decides transitions, `MeetingPromptState` /
  `DismissMeetingPrompt` / `AcceptMeetingPrompt(title)` serve the sticky
  frontend prompt (`meeting-prompt` event), `AcceptMeetingPrompt` calls
  normal `StartMeeting` and shows the compact bar if the dashboard is
  hidden. Hidden dashboard sends a `steno/notify` notification with Start
  meeting/Dismiss actions; `dashboardHidden` tracks tray hiding, restore
  closes the notification and re-emits the prompt. `SaveAdvanced`, `SaveDanger`, `SaveAppearance`, `ApplyHotkey`
  (saves config, rebinds runtime backend and returns
  `HotkeyApplyResult{error, backend, detail}`), `DownloadModel` /
  `DeleteModel`, `FetchModels` (llm.ListModels with current form key),
  `TestCleanup` (current form values). Startup binds the runtime hotkey
  through `hotkey.BindRuntime` (Hyprland IPC, X11 grab or Global Shortcuts
  portal), Shutdown closes the binding.
  Single instance: `main.go` calls `dashboardinstance.Claim()` before
  Wails; `watchDashboardInstance` forwards a second launch's show request
  to `restoreDashboard`. Frontend: `panel/dashboard/frontend/dist/` (vanilla HTML/CSS/JS).
- `hyprland/` - Hyprland IPC client over `.socket.sock` (no hyprctl
  spawning): `ActiveWindow`, `Monitors`, `Clients`, `Version`,
  `CursorPos`, `FocusWindow`, `MoveWindow`, `SendShortcut`, `Reload`,
  `Binds`, `Eval`, `Bind`, `Unbind`. `ClientWindow` includes pid, hidden and visible for detection.
  Lua/classic dispatch dialect cached; `Eval`/`Bind`/`Unbind`
  use Lua `hl.bind`/`hl.unbind` long-bracket strings and only exact `ok`
  succeeds. Runtime binds are session-scoped (a config reload clears
  them), and the dashboard watcher restores the dictation bind within
  about 5s. `client_linux.go` + `client_other.go` stub + fake-socket tests.
- `model/` - model catalog and download: `Catalog` (Unified English 0.6B,
  Parakeet v3 0.6B, Moonshine Streaming Tiny 50 MB, Small 199 MB and
  Medium 296 MB English test tiers, with URL/SHA-256/size/languages/streaming), `ByID`,
  `EntryForSelection` (auto by language), `ResolveEntry`, `ResolveModel`
  (catalog path preferred, legacy `.bin` auto fallback), `Artifact.Download`
  (HTTP + SHA-256 + atomic rename + progress), `Exists`. Used by the
  resident, dashboard catalog UI and `steno model download`.
- `vad/` - shared energy VAD (used by `live/` and `meetings/`): 20ms
  DC-removed frame RMS, adaptive `Threshold` (`max(0.002, p10(10s) x
  sensitivity)`), `SpeechThreshold` (same capped to `MinSpeechPeak` when
  floor <= `MinSpeechPeak`, used by dictation live/final), `VoicedFrames`,
  `SpeechSpans` (160ms pad, 500ms merge, >=8 voiced frames), `PeakRMS`,
  `MinSpeechPeak = 0.020`, `HasSpeechEnergy` (160ms above peak floor;
  low-energy hallucination guard used by dictation live/final and
  meetings).
- `history/` - dictation History routing and bindings: `SaveDictation`
  (`off` skips, `local` saves, `cloud` calls `CloudSaver` and on error
  falls back to local with `SyncPending`), `StubCloudSaver` returns
  `ErrCloudNotConfigured` until real cloud sync, `ListDictations`,
  `GetDictation`/`DeleteDictation` reject non-dictation sessions,
  `DefaultTitle` = `Dictation YYYY-MM-DD HH:MM`; tests cover modes, cloud
  fallback, list/detail/search/delete. `panel/bar/` saves after cleanup
  before delivery, failure logs only.
- `calendar/` - local calendar sources: `Source` (`ics_url` or `ics_file`),
  `Event`, `Status`, ICS parsing (folded lines, TZID, DURATION, cancelled and
  recurring skips), and a `Manager` that fetches with ETag or
  If-Modified-Since, caches bodies under `<data dir>/calendar`, merges and
  dedupes events, and keeps the last good parse on failure. URL sources are
  secrets resolved from the keyring by the caller.
- `store/` - local SQLite session store (`modernc.org/sqlite`, pure Go):
  `Open` (creates parent dirs + schema), `CreateSession`,
  `EndSession`, `SetSessionStatus`, `SetSessionAudio`, `AppendSegment`,
  `SaveDictation` (transactional completed dictation session + one `me`
  segment), `ListDictations` (newest-first, case-insensitive search over
  title/text/raw_text, limit), `ReplaceSegments` (transactional final-pass
  replacement), `SetSessionNotes`, `AppendSummary`, `ListSummaries`,
  `GetSession` (includes `Summaries`), `ListSessions`,
  `ListSessionsByKind`, `DeleteSession`; tables `sessions` (including
  `sync_state` migrated on open), `segments` (channel `me`/`other`) and
  `summaries` (session FK cascade, created_at, range_start_ms, range_end_ms,
  text, `sync_state` on sessions is `''` or `pending`); `DefaultPath()` is
  `<per-OS data dir>/steno.db`. Dictations and meetings share the store;
  local-first source of truth.
- `meetings/` - Phase 2 pipeline: capture (`Start`/`Stop`, mic `me` via
  configured `meetings.microphone_device` or default + system loopback
  `other` via `meetings.system_audio_device` or default sink monitor) +
  ASR (`transcribe.go`: `TranscribeChannel` VAD spans -> max 10s / 1s
  overlap windows -> Parakeet -> overlap word strip -> timestamps, skips
  windows without `vad.HasSpeechEnergy`; `LiveChannel` incremental live
  state: decodes only uncommitted window with overlap, commits finished
  segments, stable-tail commit, byte offsets; `TranscribeSession` reads
  WAVs via `audio.ReadWAVFile` and stores segments transactionally;
  `persist.go`: `SessionDir`, `DefaultTitle`, `OpenSessionAudio`
  streaming WAV writers with `WriteMic`/`WriteSystem`/`Close`/`Discard`,
  `RemoveSessionAudio` cleanup after final transcription;
  `LiveChannel.Finalize` decodes only the uncommitted tail over fullPCM;
  `ReplaceTranscribedSegments`; `notes.go` = optional transcript cleanup
  prompt/line parser (style-aware) + notes prompt with `CompleteFunc`,
  empty-section trimmer, raw fallback on error; `export.go` = Markdown/text
  meeting export formatting, transcript/summary ordering, status placeholders
  and safe filename defaults; `summaries.go` = `SelectSummaryWindow` (from start vs after last
  saved coverage) + `LiveSummary` interim prompt/segment labels, tests).
  CLI
  `steno meet capture` writes both WAVs, session row, then ASR; `meet
  transcribe -session <id>` re-runs it.
- `asrworker/` + `cmd/steno-asr-worker` - persistent Parakeet worker
  subprocess (newline-delimited JSON over stdin/stdout, base64 PCM) so the
  Wails/GTK process never loads Vulkan (`gtk_main` segfault); worker loads
  the model once, uses GPU when available with automatic CPU fallback,
  client `asrworker.Engine` falls back to in-process CPU `engine/parakeet`
  if the worker is missing or fails its handshake. Protocol has one-shot
  `transcribe` plus `stream_begin`/`stream_feed`/`stream_finish`/
  `stream_cancel` commands for streaming models; `Engine` implements
  `steno.StreamingTranscriber`. `engines.BuildMeetings`,
  `engines.BuildDictationASR` and `BuildDictationASRPath` wrap engines with
  it; per-module `asr.dictation_device` / `asr.meetings_device` (fallback
  `asr.device`) select auto/gpu/cpu. Resident panel prefers streaming when
  the loaded transcriber supports it and falls back to `live.Start` rolling
  preview otherwise; CPU setting stays in-process CPU.
- `audio/sources*` - `DefaultSystemSource` (default sink `.monitor` via
  `pactl`, `pactl info` fallback), `SystemSources` (output sink list from
  `pactl -f json list sinks`), `MicrophoneSources` (input source list from
  `pactl -f json list sources`, monitors filtered, default marked),
  `audio/readwav.go` (`ReadWAV`/`ReadWAVFile`), `audio/wav.go`
  (`WriteWAV` + streaming `WAVWriter` patching headers per chunk),
  `capture_linux.go` converts `.monitor` to
  sink node + `pw-record --properties stream.capture.sink=true` (continuous
  silence keeps timestamps aligned; `parec` fallback only without
  pw-record).
- `packaging/flatpak/` - Flatpak manifest (`dev.aerosol.Steno.yml`),
  desktop entry, metainfo, icon, build/run README and `migrate-app-id.sh`
  (copies old `org.autoschool.Steno` config/data/models, rewrites config
  paths, moves autostart, refuses while old app runs). Builds GNOME 50 runtime,
  Vulkan-enabled transcribe-cpp module (bundled to
  `libsteno-transcribe.so`), whisper/parakeet module (+ spirv-headers
  module), wl-clipboard module, steno binaries including `steno-meetbar` and
  `steno-asr-worker`;
  finish-args share network, xdg-run/hypr, xdg-run/pipewire-0, pulseaudio
  socket, org.freedesktop.secrets, org.kde.StatusNotifierWatcher and
  org.freedesktop.Notifications talk-names, device=dri for worker GPU.
  `WAILS_TAGS` is `desktop,production,webkit2_41`; no gtk-layer-shell
  dependency. Worker GPU verified inside Flatpak; CPU fallback when Vulkan
  is unavailable.
- `platform/` - environment detection facade: `Info{OS, Session, Desktop,
  CanAutoHotkey, HotkeyBackend, HotkeyNote, Flatpak, FlatpakID}`,
  `Detect()`, `HotkeyDisplay()` (SUPER maps to WIN/CMD), `detectWith` for
  injected-env tests. Linux env vars in `platform_linux.go`, macOS/Windows
  stubs in `platform_other.go`.
- `config/` - Config/LLMProfile/CleanupConfig, Load/Save/Validate
  (tests: `config/config_test.go`).
- `llm/` - BYOK chat-completions client (`Clean` for dictation, generic
  `Complete(ctx, baseURL, model, apiKey, systemPrompt, userPrompt)` for
  meeting cleanup/notes; strips thinking, 1 MiB cap; tests via httptest).
- `secrets/` - OS keyring facade (`Get/Set/Delete`, Linux `secret-tool`,
  other-OS stubs).
- `cmd/steno` - CLI: `record` (toggle only), `meet capture` (dual mic +
  system WAVs + SQLite session row + final ASR via the ASR worker),
  `meet transcribe`,
  `hotkey --install|--uninstall`
  (host: managed overlay window-rule block in `dms/binds-user.lua`,
  legacy static bind strip, removes legacy host desktop/icon/autostart
  files, reload, then runtime bind; Flatpak: runtime bind for this session
  + prints optional autostart line, uninstall clears + prints
  instructions),
  `version`, `config`, `say`,
  `capture`, `asr-check`, `model download`, `live-demo`.
  `cmd/steno-asr-worker` - standalone Vulkan/CPU Parakeet worker process
  (GGUF via transcribe.cpp, legacy `.bin` fallback, streaming protocol).
- `internal/filedialog` - Linux XDG portal `FileChooser.SaveFile` helper
  for native save dialogs (desktop-chosen picker; `ErrUnavailable` falls back
  to Wails GTK dialog; URI-to-path and option tests); non-Linux stub.
- `internal/hotkey` (installer window rules + legacy host
  launcher/autostart cleanup; static `steno-live` rule remains as the
  Flatpak/plain fallback; obsolete runtime `EnsureDictationBarRule` helper
  removed; `runtime_linux.go`: `EnsureRuntimeBind` / `ClearRuntimeBind` over
  Hyprland IPC; `backend_linux.go` `BindRuntime` selects Hyprland IPC / X11
  grab / Global Shortcuts portal and returns `BindingInfo{Backend, Detail}`;
  runtime stubs off Linux), `internal/clipboard`, `internal/x11`,
  `internal/portalinput`.
- Tests use fake engines; never touch user config/network/keyring.
  `live/live_test.go` pins first-word latency, silence gate, overlap strip.
  Gated portal protocol tests: `dbus-run-session -- env STENO_PORTAL_TEST=1 go test -p 1 ./internal/hotkey ./internal/portalinput`; backend and chord selection tests use fake binders/senders.

## Runtime deps & environment facts (Linux/Hyprland first-class)

- **Wayland (Hyprland)**: `gtk-layer-shell` (extra repo 0.10.1) is the
  intended runtime dep for the overlay's dynamic height/focus-free overlay,
  currently DORMANT (unusable through Wails, see Open items). X11 keeps
  the plain-window path. `steno hotkey --install` warns when a Wayland
  session lacks the lib.
- Hyprland-Lua 0.57.2 (this machine): `hl.window_rule` rejects unknown
  fields; valid: float/pin/size/opacity/immediate. Live binds →
  `~/.config/hypr/dms/binds-user.lua` (`conf/custom.lua` not in require
  chain). The compositor `sendshortcut` dispatcher exists only in legacy
  form; there is NO `global` dispatcher (portal hotkey path was removed in `#14`).
- **Hyprland IPC** (`steno/hyprland`): runtime code talks to
  `$XDG_RUNTIME_DIR/hypr/<instance>/.socket.sock` directly, no `hyprctl`
  spawns. Instance discovery prefers `HYPRLAND_INSTANCE_SIGNATURE` if its
  dir has a socket, else newest-mtime dir; switches on dial failure.
  Requests have NO trailing newline (`j/version\n` = unknown request).
  Queries `j/activewindow`, `j/monitors`, `j/clients`, `j/version` return
  JSON. Dispatch dialect: Lua form first (`dispatch hl.dsp.focus(...)`,
  `dispatch hl.dsp.send_shortcut(...)`), classic form if Lua syntax is
  rejected, cached. Only exact `ok` is success, `warning:` is an error.
  Event socket `.socket2.sock` is not used yet.
- **Delivery transport**: `STENO_CHORD=auto|uinput|compositor` (default
  auto = uinput primary, Hyprland IPC chord fallback, wtype last;
  compositor = Hyprland IPC only, no `/dev/uinput` access, the Flatpak
  mode). Never run two transports in one delivery.
- Wails v2 Linux facts: `BackgroundColour` alpha 255 (opaque) for the
  dictation overlay and meeting bar, no `WindowIsTranslucent`;
  WindowShow/SetSize from non-main goroutine
  lost/flicker on X11; `runtime.Quit` off main thread = gtk_main_quit
  SIGSEGV → all exits via `gracefulExit()` (SIGINT to self, Wails' own
  shutdown); Wails hooks SIGINT/SIGTERM; WebKit JSC owns SIGUSR1 (GC
  signal - firing crashes GTK); fallback finish signal = 36 (RTMIN+2);
  `gtk_layer_init_for_window` on a realized window silently breaks mapping.
- Vulkan parakeet inside the GTK/WebKit process segfaults `gtk_main` →
  GUI processes never load Vulkan: dictation/meetings run through
  `steno-asr-worker` (GPU auto or CPU fallback) or in-process CPU; the
  parakeet-cli bridge also stays out of process.
- The user's `rg` config omits line numbers - always pass explicit flags.

## Build / run

```
make build      # bin/steno (CLI)
make panel      # bin/steno-live (standalone GTK layer-shell bar; cgo flags from Makefile)
make dashboard  # bin/steno-dashboard + bin/steno-meetbar (Wails, same tags)
make test|vet   # all packages
make dev        # 1s watcher rebuilding all binaries (docs/dev-loop.md)
```

Run (daily): `flatpak run dev.aerosol.Steno` or the single "steno"
launcher entry (host dev binary: `setsid bin/steno-dashboard &`); hotkey
SUPER+SHIFT+D toggles
dictation (bind → `steno record`). Socket:
`echo '{"cmd":"status"}' | socat - UNIX-CONNECT:$XDG_RUNTIME_DIR/steno/live.sock`
(`start`/`finish`/`toggle`/`cancel`/`resize`/`status`/`quit`).
Logs: `tail -f $XDG_RUNTIME_DIR/steno/live.log`. Close: ✕ hides or cancels
the bar (resident stays up); switch Home dictation off or `pkill -x
steno-live` to stop it. Session-scoped runtime state (socket, log, lock).

## Decisions log (grill 2026-12-17)

Persistent bar visible whenever steno runs, ✕ cancels or hides without
stopping the resident, hotkey dictates (toggle via socket, resident owns
start/finish, hotkey starts the resident if it is off). Clipboard-only
delivery (typing retired), grace ~200ms before paste chord (STENO_GRACE_MS
tunable), terminal-class chord detection, clipboard save/restore +
cliphist delete. No focus re-check before delivery (user owns focus at
finish). No cancel key/ESC bind for now. Live schedule 200ms/0.15s with
silence gate + overlap strip. One fixed expanded window (460×280,
scrollable transcript, no expand button - it did nothing). Portal hotkey
dormant, layer-shell binder dormant. Fillers: config in the upcoming
dashboard + VAD tuning as follow-ups.

See also [DESIGN.md § Decisions log](DESIGN.md#decisions-log-grill-2026-12-15)
and [docs/research/overlay-dictation-architecture.md](docs/research/overlay-dictation-architecture.md).

## Open items

- **Windows port** (plan in [docs/plan-windows-port.md](docs/plan-windows-port.md), research in [docs/research/windows-port.md](docs/research/windows-port.md)):
  Phases 0-2 landed (`eb800b6`, `9055c76`, `9ba4412`, `7183bd2`). Windows
  `CGO_ENABLED=0` builds all five exes (`steno`, `steno-asr-worker`,
  `steno-dashboard`, `steno-meetbar`, `steno-live`) and CI has separate
  `Linux build` and `Windows build` workflows. Windows paths now use
  `%APPDATA%\steno` for config, `%LOCALAPPDATA%\steno` for data and
  `%LOCALAPPDATA%\steno\run` for runtime sockets via `runtimedir`.
  Added Windows single instance, detached helpers, Wails quit lifecycle,
  `Shell_NotifyIconW` tray, `RegisterHotKey` backend, Win32 clipboard with
  history exclusion, `SendInput` paste, foreground window/focus helpers and
  Credential Manager secrets. Windows runner tests cover AF_UNIX sockets,
  config paths, platform info, shortcut/terminal helpers and credential
  round-trip. WASAPI capture and device enumeration landed in `72a7fbe`
  (#53): Windows-only `audio` Recorder/Stream, `loopback:` render sources,
  shared PCM converter to 16 kHz mono s16le and pure unit tests.
  `panel/winbar` is now the Wails bar with Controller integration, hidden
  warm start, live events, resize cap and position persistence (#54).
  Windows meetings use the same dashboard/meetbar pipeline with WASAPI
  loopback for `other` (QPC-gap silence padding keeps it aligned with the
  continuous mic channel) and peak-channel downmix. Empty streaming WAVs
  (for example a silent system channel) decode as an empty channel instead
  of failing retry transcription. Auto-detect remains a no-op on Windows
  until #58 adds a Windows detector.
  `packaging/windows/build.sh` generates `rsrc_windows_amd64.syso` with
  `windres` for every exe: icon resource IDs 1 and 3 (Wails uses 3, tray
  loads 1) plus the PerMonitorV2/supportedOS/longPath manifest. `*.syso`
  stays gitignored. The bound struct is exported `App` so JS reaches
  ResizeWindow/CloseBar
  at `window.go.main.App`; the bar expands to 280 px with scrolling
  transcript, has no CSS border (relies on the DWM frame), and its ✕ only
  cancels/hides while the resident and hotkey stay active. Windows hotkey
  input accepts displayed WIN/CMD aliases. WASAPI parses the extensible
  SubFormat GUID, prefers the communications capture endpoint, uses
  peak-channel downmix and AGC up to 40x on microphone capture, and logs
  endpoint, format, preamp and capture peak to live.log.
  `packaging/windows/build.sh` builds UCRT64 MinGW engine DLLs with CPU and
  Vulkan (`ggml-vulkan.dll` plus bundled `vulkan-1.dll`) and links cgo
  Windows binaries including `steno-asr-worker.exe` (#55, GPU build).
  The worker logs GPU/CPU backend and falls back to CPU when Vulkan is
  unavailable.
  MSI packaging landed in `6a9847c` (#56): WiX per-user MSI, Start Menu
  shortcut, optional startup feature, bundled DLLs, icon and portable zip
  in `.github/workflows/windows.yml`. Windows meetings capture and WASAPI
  loopback landed in `3e1015a` (#57) and are awaiting hardware verification.
  `v0.9.0-beta.1` attaches the Windows MSI and portable zip to the GitHub
  release. Installation, data paths and the manual checklist are in
  `docs/windows-testing.md`. Windows meeting detection enumerates top-level
  windows with process binary names and active WASAPI capture sessions,
  handles browser/Electron audio child processes and ignores system audio
  services. Notifications use tray balloons through the active tray icon or
  a temporary one, with a click restoring the dashboard prompt. Remaining:
  code signing (#59) and live Windows 11 verification for #50 to #58, #63
  and #67. macOS is not scoped yet.
- **Portability / packaging**: Phase 0 (Hyprland IPC client, no hyprctl
  spawns, `STENO_CHORD=compositor` chord without uinput) and Phase 1
  (model resolver/downloader, Flatpak hotkey bound automatically at
  runtime via Hyprland IPC with optional copyable login autostart line,
  `packaging/flatpak` manifest built and verified with org.flatpak.Builder)
  are done. Non-Hyprland Linux runtime hotkey/paste backends landed in
  `#8` (X11 XGrabKey+XTEST, Global Shortcuts+RemoteDesktop portals,
  pure-Go xgb, no `/dev/uinput`); live verification matrix still pending
  on KDE/GNOME/X11. `/dev/uinput` udev rule remains optional for non-Flatpak
  Hyprland auto fallback. Flatpak publication (public source URL, Flathub
  metadata) and AppImage are future work. See `docs/plan-hyprland-ipc.md`
  and `docs/research/flatpak-packaging.md`.
- **Dashboard modules**: Home + History + Meetings + Settings are live
  (cleanup, dictation, history save mode, advanced, danger zone). Home
  fills any window size, has a Download model / Delete model flow for
  testing downloads, and status names the hotkey. History saves completed
  dictations locally with off/local/cloud-stub modes, raw versus cleaned
  toggle and delete; cloud fallback rows stay pending for future sync.
  Phase 2 capture/store foundation landed
  (`steno meet capture`, see [docs/meetings.md](docs/meetings.md)) with
  final-pass chunked Parakeet ASR, Settings > Meetings microphone +
  system-audio pickers, and the Meetings page with streaming-to-disk
  capture, live timeline preview, saved sessions list/detail, retry and
  delete; WAVs are removed after transcription succeeds (see
  [docs/meetings.md](docs/meetings.md)); next live cleanup, notes, Ingest
  v2 seam, then Agents.
- **Cleanup follow-ups**: prompt tuning after real use, a filler-only
  toggle separate from LLM cleanup if still wanted, full multi-profile UI
  when a second feature (meeting notes) needs its own profile. Base
  Parakeet 0.6b quality limits remain (proper nouns "Steno" → "staying
  out") - see [docs/live-preview.md](docs/live-preview.md) failure-modes
  table.
- Layer-shell overlay remains a future roadmap idea (`#9`, standalone GTK
  overlay, no Wails); the unused Wails binding was removed in `#14`.
- Meetings (phase 2): dual capture, channel labels, SQLite store, Ingest
  v2 queue; recorder v1 untouched until acceptance.
