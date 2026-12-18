# steno — session handbook

> Local speech-to-text for dictation and meetings; works in the auto-school
> ecosystem as **auto-school-recorder v2** (capture + Ingest v2 successor).
> Go, MIT, all major OSes targeted (Linux first-class ships first).
> Not committed policy: this file is the living handoff doc — update it when
> state changes. Design rationale and contracts live in [DESIGN.md](DESIGN.md).

## Status (2026-12-17)

**Phase 1 (dictation) WORKING — persistent-app architecture.**
`steno-live` runs like any app (session autostart via
`steno hotkey --install`), bar VISIBLE always, hidden never; ✕ = quit
(discard if recording). Hotkey SUPER+SHIFT+D only DICTATES:
`steno record` → `SendToggle` over `$XDG_RUNTIME_DIR/steno/live.sock`
(resident decides start/finish; never spawns/closes — when steno is
closed the socket doesn't exist and the press does nothing). Delivery:
clipboard-ONLY (typing retired after the uinput chord disaster — a
finish press held SUPER+SHIFT while synthetic letters fired Hyprland
binds per keystroke = session logout). 200ms grace before the paste (STENO_GRACE_MS override)
chord (TUNING KNOB — flagged, likely can lower), terminal-class chord
detection (Ctrl+Shift+V / Ctrl+V), clipboard save/restore + cliphist
delete after 10s. Visualizer = real mic RMS (25Hz level events).
Panel diagnostics: `$XDG_RUNTIME_DIR/steno/live.log`.
Portal hotkey client (internal/hotkey, godbus) is DORMANT behind
STENO_PORTAL_HOTKEY=1: registers fine on hyprland portal, but
Hyprland-Lua 0.57.2 exposes no `global` dispatcher, so keypresses can't
reach the session. Engine: parakeet CPU in-process (Vulkan segfaults
GTK processes); bridge CLI keeps GPU for batch. Renderer
gotchas baked in: BackgroundColour alpha 0 for CSS glass,
geometry post-map only, gtk_main_quit off-thread = segfault
(gracefulExit via Wails' own SIGINT shutdown).

**Gated WIP** (tags `checkpoint/live-overlay-wip`, `checkpoint/daemon-wip`):
live streaming engine (works headless), Wails overlay + resident daemon
(empty-transcript bug in daemon session context — root cause unknown;
overlay focus-return fix written, gated behind config asr.overlay/daemon).
Wails panel source lives in panel/ (thin daemon view).

## Layout & the contracts that matter

- `cmd/{stenod,steno}` daemon + CLI. `steno.go` root package = **interfaces only**
  (`Transcriber`, `Engine`). Engines in `engine/<name>/` call bindings only.
- **All cgo lives in `sys/whispercpp/`. Nothing else may import C.** Pure
  builds: `CGO_ENABLED=0 go build -tags client`.
- OS differences (capture, paste, hotkey) live behind **build-tag facades** in
  `internal/{audio,paste,hotkey}` — one interface, per-OS files
  (`foo_linux.go`, `foo_windows.go`, `foo_darwin.go`; sherpa-onnx-go pattern).
- Config: `~/.config/steno/config.json` + shipped schema; **CI test keeps
  schema and structs in sync** (this test has caught real drift in peer
  projects — do not delete it). Models in `$XDG_DATA_HOME/steno/`, runtime in
  `$XDG_RUNTIME_DIR/steno/`. Env override nesting: `STENO__SECTION__KEY`.
  Secrets (LLM keys, ingest token) resolve from the OS **keyring**; never
  write secret values into the config file or logs.
- Tests use the **fake engine** + committed golden audio; tests never touch
  user config, systemd, network, or keyring.

## Runtime deps (session kind matters)

- **Wayland (Hyprland, first-class)**: `gtk-layer-shell` (extra repo,
  v0.10.1) — REQUIRED for the overlay's dynamic height, top-center
  anchoring, above-all z-order and no-focus-steal (Wayland forbids
  client-side geometry; normal windows can neither move nor resize
  themselves, so the overlay must be a layer surface). Installer
  warns when missing. X11 keeps the plain-window path (client geometry
  works there) — runtime branches on `XDG_SESSION_TYPE`/`WAYLAND_DISPLAY`.

## Build / run

Build-time deps for the Vulkan engine path (Arch): `cmake`, `vulkan-headers`,
`spirv-headers`, `shaderc` (glslc). Runtime needs only `vulkan-icd-loader` +
GPU driver. Full matrix + rebuild commands: [third_party/PIN.md](third_party/PIN.md).
End users of release binaries need none of the build-time list (packaging
encodes it later via goreleaser/AUR makedepends).

```
go build -o bin/stenod ./cmd/stenod        # cgo build (engines)
CGO_ENABLED=0 go build -o bin/steno ./cmd/steno   # client/control-only
go test ./...
```

Run as a **systemd user service**; logs are `slog` → stderr → journald
(`journalctl --user -u stenod`). `--debug` for verbose. No emojis in logs.

## Commands (daemon control)

Second invocation of the binary toggles panel visibility (single-instance
unix socket in `$XDG_RUNTIME_DIR/steno.sock`). CLI subcommands talk to the
daemon over the same socket; the localhost HTTP API (SSE `/v1/events`)
serves the panel and agents.

## Integration: auto-school Ingest v2

Contract table + idempotency rules in [DESIGN.md](DESIGN.md) — authoritative
source: `auto-school/docs/planning/recorder-decoupling-plan.md` §3 and
`auto-school-recorder/README.md` (repo family at `/mnt/dev/Repos/`).
Non-negotiables: Bearer per-user ingest token; **derived-first** submission
(`POST /api/ingest/session` with transcript/notes; media optional);
resumable disk queue (`pending-uploads.jsonl`), replay-on-boot; every server
op is an idempotent upsert, so at-least-once replay is safe.

**Recorder v1 (`auto-school-recorder`) stays untouched until steno phase 2
passes acceptance** (lecture captured locally → transcript+notes visible in
the auto-school web app without media). Teams auto-join is NOT rebuilt in v1.

## AI layer

- BYOK **profiles** (named OpenAI-compatible endpoints) assigned per feature;
  assigned per feature in config. CF AI Gateway is one possible profile — see
  `docs/research/cf-ai-gateway-notes.md` before touching it: direct provider
  calls win for latency-sensitive dictation; gateway earns its keep in the
  **managed flow** (admin-configured, credit-metered — roadmap persona, must
  be written into any managed-config work).
- **Agent mode** spawns `pi -p --no-prompt-templates "<prompt>"` per deep task
  (cwd = neutral dir; MCP tools available). Do NOT make a resident agent.
- **Focus mode** = scope (folder/files) constraining quick search and
  grounding agent answers.
- STT never routes through Cloudflare or any LLM gateway.

## Reference implementation notes (from meeting-copilot, reusable)

- Panel: Wails v2 + webkit2gtk-4.1 needs build tag `webkit2_41` on Arch.
  `/mnt/dev/repos/meeting-copilot` — retarget its UI in phase 3.
- Hyprland: `hl.window_rule` rejects unknown fields (whole rule dropped);
  valid: `float/pin/size/opacity/immediate`. Always put live binds in
  `~/.config/hypr/dms/binds-user.lua` — `conf/custom.lua` is not in the
  require chain.
- opencode gateway requires `x-opencode-session` header on chat completions;
  `deepseek-v4.1-flash` answers with `reasoning_tokens: 0` by default.
- User's `rg` config omits line numbers — never rely on default rg output
  format; always pass explicit flags.
- DeepSeek-format models may inline `<think>` blocks — strip defensively.

## Decisions log

See [DESIGN.md § Decisions log](DESIGN.md#decisions-log-grill-2026-12-15) —
all-OS targets, `steno` name, derived-first ingest, channel speaker labels,
per-call agent mode, CF-gateway-as-profile/managed-persona, Teams auto-join
stays on recorder v1, MIT.

## Open items

- Layer-shell overlay (Wayland): implement gtk-layer-shell binding
  (~80 lines cgo, panel/layershell_linux.go — DORMANT, works but
  unusable through wails) — layer OVERLAY, keyboard NONE, anchors TOP,
  namespace "steno". FINDINGS: wails realizes its window before
  OnStartup, and gtk_layer_init_for_window on a REALIZED window
  silently breaks mapping (window never appears) — layer init must
  precede realization, which wails' lifecycle does not offer. Also:
  GDK_BACKEND=x11 makes the webkit view render BLANK under XWayland
  (reverted). CONCLUSION: growth/expand + anchoring need the phase-2
  standalone GTK overlay app (hyprwhspr mic-osd pattern: plain GTK +
  gtk-layer-shell, no wails). Until then the bar is a fixed 440x54
  pill; transcript also lands on the clipboard every time.

- Filler-word cleanup pass ("yeah", "like", repeats survive transcription —
  live ticks show them): LLM cleanup profile at finalize, optional + OFF for
  raw output. Roadmap, phase 2+.

- Phase 1 engine DONE: sys/whispercpp cgo (first-party bindings, replace ->
  vendored submodule v1.9.5) + engine/whispercpp; model
  ggml-large-v3-turbo-q5_0 at $XDG_DATA_HOME/steno/models/. GPU via Vulkan
  (4080 SUPER verified). whisper.cpp built SHARED so the vulkan backend
  registers; static --whole-archive fails (duplicate shader objects).
- `make build|vet|test` are the ONLY entries — they export the cgo flags;
  bare `go build` fails at link (that failure is the lesson, keep it).
- CPU-only fallback build flag if Vulkan toolchain absent
  (-DGGML_VULKAN=OFF) — document in bootstrap/doctor once exists.
- Panel port: depends on phase 3; until then meeting-copilot keeps consuming
  OpenWhisper.
