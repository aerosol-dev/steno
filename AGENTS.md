# steno - agent handbook

> Local speech-to-text for dictation and meetings; works in the auto-school
> ecosystem as **auto-school-recorder v2** (capture + Ingest v2 successor).
> Go, MIT, all major OSes are supported targets (Linux ships first-class
> first). This file is the living handoff doc - update it when state
> changes. Design rationale, personas, contracts and phasing live in
> [DESIGN.md](DESIGN.md); read it before making architectural choices.

## House style (binding)

- **No em dashes.** Never use the em dash character (U+2014) in comments,
  docs, UI copy, log lines or error strings. Use a comma, colon,
  parentheses, or a plain hyphen (` - `).
- **No semicolons for lists.** Separate list items in prose, comments, UI
  copy and docs with commas or slashes, or use bullets. Semicolons in code
  syntax are fine. The freedesktop `.desktop` `Categories=` and
  `Keywords=` values are machine list syntax required by the spec, so
  they are exempt.

## Docs index - the source of truth, read these first

| Doc | What it holds |
| --- | --- |
| [DESIGN.md](DESIGN.md) | Identity/personas (Personal + Managed), platform matrix, architecture, flows (dictation, meetings, AI layer), Local API, Ingest v2 contract, **phasing + acceptance**, v1 scope, decisions log (grill 2026-12-15). |
| [README.md](README.md) | What steno is, quickstart on this machine, using it, build commands. |
| [docs/dev-loop.md](docs/dev-loop.md) | `make dev` watcher (rebuilds ~1s after a `.go` save), pre-commit hook scope. |
| [docs/live-preview.md](docs/live-preview.md) | Live preview internals: every constant (liveTick, min-new, overlap, stable-N), adaptive VAD (`voiceThreshold` = max(0.006, p10×2.2), `speechSegments` spans, minVoicedFrames), tick/commit algorithm, `Stop()` VAD-segmented final decode, failure modes table (Yeah/Thank you/Продолжение hallucinations, duplicate preview, commit-boundary fragment), diagnostics (`STENO_TICK_LOG`, `STENO_SAVE_AUDIO`, wav replay), test list. |
| [docs/research/overlay-dictation-architecture.md](docs/research/overlay-dictation-architecture.md) | Survey of hyprwhspr / whisper-overlay / OpenHyprWhisper / SwayOSD: resident daemon + resident overlay, layer-shell overlays, delivery ladder, FIFO/socket IPC, hotkey patterns. Recommended architecture for steno. |
| [docs/research/cf-ai-gateway-notes.md](docs/research/cf-ai-gateway-notes.md) | Cloudflare AI Gateway endpoints/auth/caching. When it wins (managed flow) vs direct provider (latency-sensitive dictation). Read before touching AI routing. |
| [docs/research/go-speech-standards-cheatsheet.md](docs/research/go-speech-standards-cheatsheet.md) | Layout/config/logging/cgo/testing conventions from peer Go speech projects. |
| [third_party/PIN.md](third_party/PIN.md) | Vendored toolchain (whisper.cpp / parakeet), versions, rebuild commands. |
| Ingest v2 (external) | `auto-school/docs/planning/recorder-decoupling-plan.md` §3, `auto-school-recorder/README.md` (repo family at `/mnt/dev/Repos/`). |

## Status (2026-12-17, late)

**Phase 1 (dictation) WORKING - persistent overlay app.** `steno-live`
runs like any app (autostart via `steno hotkey --install` → managed block
in `~/.config/hypr/conf/autostart.lua`; visible launcher entry is
`~/.local/share/applications/steno-dashboard.desktop` ("steno"), with
steno-live.desktop hidden as a portal helper + icon `steno.svg`). The
bar is a persistent 460×280 window (float+pin rule) - visible whenever
steno runs; ✕ = quit (discard if recording). The hotkey SUPER+SHIFT+D opens
dictation: `steno record` sends `livecontrol.SendToggle` over
`$XDG_RUNTIME_DIR/steno/live.sock`; if the resident isn't running it
spawns `steno-live` detached, waits for the socket, then toggles.

- **Live preview** (shared `live/`): ticks 200ms, min-new 0.15s, stable-2
  commit, word-by-word UI reveal. VAD is ADAPTIVE: threshold =
  max(0.006, p10(frame RMS over last 10s) × 2.2), speech pieces trimmed
  (speechSegments: 160ms pad, 500ms merge gap, ≥8 voiced frames or
  dropped as noise blip) in BOTH ticks and the final decode. Commit
  boundary = end of last speech piece. Overlap strip normalized (up to
  12 words, plural-tolerant). Onset blip guard for lone first words.
  First preview ~0.2–0.5s. `live.Stop()` VAD-segments then re-decodes the
  WHOLE recording for the final text (full accuracy). Details + failure
  modes: [docs/live-preview.md](docs/live-preview.md).
- **Dashboard + LLM cleanup**: one desktop app - `steno-dashboard`
  (launcher "steno", `make dashboard`): sidebar modules Home (dictation),
  Settings, and Soon placeholders (History, Meetings, Agents). Home has a
  Dictation card: on/off toggle for the resident bar (starts/stops
  `steno-live` via its control socket), hotkey keycaps, "Open dictation
  bar" button (same toggle as the hotkey). Settings = LLM cleanup toggle,
  OpenAI-compatible Base URL (`/v1`) + model + API key (key stored in the
  OS keyring via `secret-tool`, never in config), plus a Test button.
  When enabled, the panel runs the final transcript through
  `llm.Clean` (config `cleanup.{enabled,profile}` + `llm[]` profile) before
  delivery; raw text is the fallback. Key resolution: profile `key_env`
  env first, then keyring account `llm:<profile>`.
- **Delivery**: clipboard-ONLY (letter-typing retired after a held
  SUPER+SHIFT + synthetic letters fired Hyprland binds = session logout).
  `wl-copy` → **200ms grace** (`STENO_GRACE_MS` env override) → one uinput
  ctrl+v chord (terminal classes get ctrl+shift+v) → clipboard restore +
  cliphist delete after 10s. The compositor `sendshortcut` path returns
  success but injects nothing on Lua-Hyprland - uinput chord is primary.
- **Engine**: in-process parakeet on CPU (Vulkan decodes inside a
  GTK/WebKit process segfault `gtk_main`; the bridge subprocess keeps GPU
  for batch). Model preloaded at resident startup.
- **Panel diagnostics**: `$XDG_RUNTIME_DIR/steno/live.log` - every stage
  incl. `first live update at +Xms`, `delivered ok`, `FAIL:`.
- **Dormant**: portal hotkey (internal/hotkey, godbus - registers fine on
  Hyprland portal, but Hyprland-Lua 0.57.2 has no `global` dispatcher so
  keypresses can't reach the session; `STENO_PORTAL_HOTKEY=1`),
  gtk-layer-shell binding (panel/layershell_linux.go - Wails realizes the
  window before OnStartup so layer init silently breaks mapping; needs a
  phase-2 standalone GTK overlay), `stenod` daemon (checkpoint/daemon-wip,
  empty-transcript bug unresolved) and headless batch child
  (`steno record --child`) as fallback.

**Known rough edges**: filler words ("um", "uh") survive in transcripts
(LLM cleanup optional), one-word preview hallucinations can still flash
at speech onset, the window is fixed size (no expand-down, Wayland forbids
client geometry on plain GTK3 windows).

## Plan

Per [DESIGN.md](DESIGN.md) Phasing & acceptance:

- **Phase 1 - dictation**: hotkey + VAD + local Parakeet + paste + one
  cleanup profile + history. Acceptance: replace hyprwhspr for a full day.
  *Done except* cleanup profile/history.
- **Next (being scoped, 2026-12-17)**: an optional **settings/dashboard
  panel** as the app surface steno builds its other capabilities on
  (settings, history, meetings, agents…). First candidate settings:
  filler-word cleanup (`cleanup.fillers` - remove um/uh/er/hmm from final
  text), VAD sensitivity, delivery options, hotkey. A separate Wails app
  (single-window Wails v2; the overlay keeps its own binary) reading/
  writing the same config.
- **Phase 2 - meetings → auto-school**: dual capture (mic + system
  loopback, channel labels `Me`/`other`), chunked ASR, SQLite history,
  derived-first Ingest v2 (`POST /api/ingest/session`) + resumable
  `pending-uploads.jsonl` queue; recorder v1 untouched until this passes.
- **Phase 3 - live + polish**: SSE transcript → panel, notes profiles,
  MCP server, layer-shell overlay (standalone GTK), macOS/Windows facades.
- **Roadmap**: managed persona (admin-configured, CF AI Gateway,
  credit-metered), Teams auto-join stays on recorder v1.

## Config

- **File**: `~/.config/steno/config.json` - package `steno/config`
  (`config/`, moved out of `internal/` so the panel/settings apps can
  import it; `Load`, `Save`, `Validate`): Defaults → file overlay; a
  **missing file is fine** (defaults apply), a **malformed file is an
  error** (typos must not silently no-op).
  `Validate()` enforces invariants (engine command needs `{{.file}}`,
  asr.mode local|cloud, engines parakeet|whispercpp|cloud, sample_rate
  16000, LLM profile names unique + URL ends `/v1`, cleanup profile
  defaults to "cleanup").
- **Keys** (`config/config.go`): `debug`, `daemon`, `hotkey`,
  `model_path` (whisper), `sample_rate`, `language`, `llm[]`
  {name,url,model,key_env}, `cleanup.{enabled,profile}` (LLM cleanup pass:
  `profile` names an `llm[]` entry, default "cleanup"),
  `engine.command` (cli bridge, `{{.file}}` placeholder, split on spaces,
  no shell), `asr.{mode,dictation,meetings,parakeet_model_path,deliver,
  overlay}`. `asr.deliver` (type/paste) and `asr.overlay` are relics - the
  live resident owns delivery now.
- **LLM cleanup (BYOK)**: when `cleanup.enabled`, the final transcript is
  sent to the profile's OpenAI-compatible `/chat/completions` (package
  `steno/llm`, 12 s timeout). The prompt removes fillers/stutters, fixes
  punctuation/homophones, strips `thinking` blocks, and sends the
  `x-opencode-session` header for the opencode gateway. Any failure
  delivers the RAW transcript (logged `cleanup skipped/failed`). Live
  preview is never cleaned. API key resolution at use time: profile's
  `key_env` env var first, then the OS keyring (package `steno/secrets`,
  Linux = libsecret via `secret-tool`, attributes `service=steno
  account=llm:<profile>`). The dashboard writes it to the keyring only,
  never into config/logs.
- **Runtime knobs read directly by the panel** (not in config.json):
  `STENO_GRACE_MS` (paste grace ms, default 200), `STENO_PORTAL_HOTKEY=1`
  (try dormant portal hotkey).
- **Module seam**: `panel/` is its own Go module (`go.work` workspace,
  import path `steno/panel` - allowed to import `steno/...` incl.
  `internal/*` by the internal-prefix rule). Shared code: `steno` root
  interfaces, `config`, `llm`, `secrets`, `live`, `livecontrol`, `paste`,
  `uinput`, `audio`, `engine/*`, `sys/*`. `steno-live` now reads config
  (`config.Load` at finalize for cleanup) - the model path is still a
  flag/default.
- **Not built yet**: DESIGN.md asks for a shipped JSON Schema + CI sync
  test (config structs ↔ schema) - no schema file or sync test exists in
  this repo yet. Env override nesting `STENO__SECTION__KEY` is also not
  wired in `config.go` (comment says "added in a later step").
- **Secrets** (LLM keys, ingest token) resolve from the OS keyring
  (`steno/secrets`) / env (`key_env`); never write secret values into
  config or logs. Linux keyring = gnome-keyring via `secret-tool`.
- Models in `$XDG_DATA_HOME/steno/models/`, runtime in
  `$XDG_RUNTIME_DIR/steno/`.

## Layout & contracts that matter

- `steno.go` root package = **interfaces only** (`Transcriber`, `Engine`).
  Engines in `engine/<name>/` call `sys/` bindings only.
- **All cgo lives in `sys/{whispercpp,parakeet}/`**; build via `make` only
  (it exports `CGO_CFLAGS/CGO_LDFLAGS` pointing at the vendored toolchain,
  a bare `go build` fails at link, that failure is the lesson).
- OS differences behind **build-tag facades**: per-OS files
  (`_linux.go`, `_other.go`): `audio/` (capture: pw-record/parec),
  `paste/` (focused-window queries + focus dispatch), `uinput/` (virtual
  keyboard + paste chord), `internal/clipboard/` (wl-copy, cliphist,
  chord injection), `internal/hotkey/` (Hyprland binds + portal client).
- `live/` - shared streaming loop (ticks, adaptive VAD, silence gate,
  overlap strip, stable commits, final VAD-segmented decode). Imported by
  panel and engines.
- `livecontrol/` - the overlay control socket protocol (public, used by
  both `cmd/steno` and `panel`).
- `panel/` - Wails (v2, webkit2gtk-4.1 `webkit2_41` tag) overlay app:
  `app.go` state machine + socket command handler, `layershell_linux.go`
  (dormant), `frontend/dist/` (vanilla HTML/CSS/JS: word-by-word reveal,
  scrollable transcript, real RMS waveform via `level` events).
- `panel/dashboard/` - the **steno desktop app** (`steno-dashboard`,
  window title "steno", floating 960×660 via window rule): sidebar
  modules = Home (Dictation: resident toggle, hotkey keycaps, "Open
  dictation bar") / Settings (LLM cleanup + Test) / Soon placeholders
  (History, Meetings, Agents). Bindings: `State()` /
  `SetDictation(on)` (spawn sibling `steno-live` detached via
  `detach_linux.go` Setsid, or `SendQuit`; waits for the socket) /
  `OpenDictationBar()` (start resident if needed + `SendToggle`),
  `LoadSettings()` (SettingsView - never returns secrets, only
  `keyStored`), `SaveSettings(SettingsInput)` (config.json + keyring),
  `TestCleanup(sample)`. Frontend: `panel/dashboard/frontend/dist/`
  (vanilla HTML/CSS/JS, pages switched by nav).
- `config/` - Config/LLMProfile/CleanupConfig, Load/Save/Validate
  (tests: `config/config_test.go`).
- `llm/` - BYOK chat-completions client (`Clean(ctx, baseURL, model,
  apiKey, text)`; tests via httptest).
- `secrets/` - OS keyring facade (`Get/Set/Delete`, Linux `secret-tool`,
  other-OS stubs).
- `cmd/steno` - CLI: `record` (toggle only), `hotkey --install|--uninstall`
  (writes managed blocks: bind + rule in `dms/binds-user.lua`, autostart in
  `conf/autostart.lua`, desktop entry + icon; uninstall strips all + kills
  resident), `version`, `config`, `say`, `capture`, `asr-check`,
  `live-demo`. `cmd/stenod` - daemon (gated WIP).
- `internal/record` - lockfile + SpawnChild + StopOverlayChild (signal 36
  fallback); `internal/hotkey` (installer: managed binds/rule/autostart
  blocks + desktop entries: steno-dashboard.desktop = visible "steno"
  launcher, steno-live.desktop = NoDisplay helper for the portal router;
  window rules for steno-live and steno-dashboard), `internal/clipboard`.
- Tests use fake engines; never touch user config/network/keyring.
  `live/live_test.go` pins first-word latency, silence gate, overlap strip.

## Runtime deps & environment facts (Linux/Hyprland first-class)

- **Wayland (Hyprland)**: `gtk-layer-shell` (extra repo 0.10.1) is the
  intended runtime dep for the overlay's dynamic height/focus-free overlay,
  currently DORMANT (unusable through Wails, see Open items). X11 keeps
  the plain-window path. `steno hotkey --install` warns when a Wayland
  session lacks the lib.
- Hyprland-Lua 0.57.2 (this machine): `hl.window_rule` rejects unknown
  fields; valid: float/pin/size/opacity/immediate. Live binds →
  `~/.config/hypr/dms/binds-user.lua` (`conf/custom.lua` not in require
  chain). Autostart → `conf/autostart.lua` (`hl.on("hyprland.start")` +
  `hl.exec_cmd`). The compositor `sendshortcut` dispatcher exists only in
  legacy form and no-ops on this build; there is NO `global` dispatcher
  (portal hotkey dead-end). `hyprctl` needs the LIVE instance signature
  (newest dir under `$XDG_RUNTIME_DIR/hypr`; stale dirs sort first).
- Wails v2 Linux facts: `BackgroundColour` alpha must be 0 (255 = opaque
  slab under the CSS glass); WindowShow/SetSize from non-main goroutine
  lost/flicker on X11; `runtime.Quit` off main thread = gtk_main_quit
  SIGSEGV → all exits via `gracefulExit()` (SIGINT to self, Wails' own
  shutdown); Wails hooks SIGINT/SIGTERM; WebKit JSC owns SIGUSR1 (GC
  signal - firing crashes GTK); fallback finish signal = 36 (RTMIN+2);
  `gtk_layer_init_for_window` on a realized window silently breaks mapping.
- Vulkan parakeet inside the GTK/WebKit process segfaults `gtk_main` →
  panel runs parakeet CPU-only; the parakeet-cli bridge keeps GPU.
- The user's `rg` config omits line numbers - always pass explicit flags.

## Build / run

```
make build      # bin/steno (CLI)
make panel      # bin/steno-live (overlay; webkit2_41 tag, cgo flags from Makefile)
make dashboard  # bin/steno-dashboard (dashboard app; Wails, same tags)
make test|vet   # all packages
make dev        # 1s watcher rebuilding all binaries (docs/dev-loop.md)
```

Run: launch the resident `steno-live` (autostart at login, launcher entry
"steno", or `setsid bin/steno-live &`); hotkey SUPER+SHIFT+D toggles
dictation (bind → `steno record`). Socket:
`echo '{"cmd":"status"}' | socat - UNIX-CONNECT:$XDG_RUNTIME_DIR/steno/live.sock`
(`start`/`finish`/`toggle`/`cancel`/`resize`/`status`/`quit`).
Logs: `tail -f $XDG_RUNTIME_DIR/steno/live.log`. Close: ✕ button or
`pkill -x steno-live`. Session-scoped runtime state (socket, log, lock).

## Decisions log (grill 2026-12-17)

Persistent bar visible whenever steno runs, ✕ the only close, hotkey
dictates (toggle via socket, resident owns start/finish, hotkey starts the
resident if it is off). Clipboard-only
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

- **Hotkey per OS**: dashboard maps stored `SUPER` to `WIN` on Windows and
  `CMD` on macOS via `hotkeyDisplay` (runtime.GOOS). Verify the actual
  modifier names and bindings when Windows/macOS hotkey facades land
  (Windows key + Shift + D, Cmd + Shift + D on macOS). Linux bind is
  `SUPER + SHIFT + D`.
- **Dashboard modules**: scaffold exists - `panel/dashboard`
  (`steno-dashboard`): Home/Dictation (toggle resident + open bar),
  Settings (LLM cleanup BYOK + Test), placeholders History/Meetings/
  Agents. Next: wire Settings delivery/hotkey/VAD knobs, build the History
  and Meetings modules, decide whether icon/launcher install should also
  autostart the dashboard.
- **Cleanup follow-ups**: still to do - filler-word-only toggle separate
  from LLM cleanup (non-LLM filler strip?), prompt tuning after real use,
  other profile types (meeting notes) in the dashboard. Base Parakeet 0.6b
  quality limits remain (proper nouns "Steno" → "staying out") - see
  [docs/live-preview.md](docs/live-preview.md) failure-modes table.
- Layer-shell overlay: implement a **phase-2 standalone GTK overlay** (no
  Wails): gtk-layer-shell, layer OVERLAY, keyboard NONE, anchors TOP,
  namespace `steno` - client-sized so expand-down works, never steals
  focus. (gtk-layer-shell installed; binding in
  `panel/layershell_linux.go` is dormant.)
- `stenod` daemon empty-transcript bug (checkpoint/daemon-wip); phase-2
  meetings can reuse the socket/livecontrol patterns.
- `asr.deliver`/`asr.overlay` config relics to retire. `steno-live` reads
  config.json only for cleanup; model path is still flag/default.
- Config JSON Schema + sync test (DESIGN.md requirement, not built yet).
  `STENO__SECTION__KEY` env overrides not wired.
- Meetings (phase 2): dual capture, channel labels, SQLite store, Ingest
  v2 queue; recorder v1 untouched until acceptance.
- Clean up old gated tags/branches when phase 2 lands
  (`checkpoint/live-overlay-wip`, `checkpoint/daemon-wip`).
