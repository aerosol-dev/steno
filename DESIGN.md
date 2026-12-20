# steno - design

> Local speech-to-text for dictation and meetings. Created to work in the
> auto-school ecosystem as **auto-school-recorder v2** (capture + Ingest v2
> successor). Go, MIT, all major OSes are supported targets.

## Identity & personas

| Persona | Who configures | AI routing | Billing |
|---|---|---|---|
| **Personal** (v1) | The user, locally. BYOK profiles in config. | Direct OpenAI-compatible endpoints (default: opencode gateway). CF AI Gateway available as just another profile. | User's own keys/accounts. |
| **Managed** (roadmap) | **Admin**, in auto-school's admin dashboard. Config is provisioned to client devices - users do not edit AI settings. | Cloudflare AI Gateway (REST API), admin-chosen models/fallbacks. | Client platform **credits**; gateway Unified Billing meters spend (5% credit fee; always-logged request metadata). |

The managed persona is the reason CF AI Gateway exists in this design at all:
its value is spend guardrails, metering, fallbacks and consolidated analytics,
not latency. See [research notes](research/cf-ai-gateway-notes.md): for short,
unique, latency-sensitive dictation calls, direct provider calls win; the
gateway is for the managed flow and resilience routing.

## Platforms

**All major OSes are supported targets.** Linux ships first-class and first;
macOS and Windows land behind the same OS-facade seams (per-OS build-tag files
re-exporting one interface - sherpa-onnx-go's pattern). Each platform has a
defined implementation path, not a "someday":

| Concern | Linux | Windows | macOS |
| --- | --- | --- | --- |
| Mic capture | PipeWire/Pulse (`parec`/`pw-record` subprocess, or malgo) | WASAPI (malgo/miniaudio) | CoreAudio (malgo) |
| System audio | Default-sink `.monitor` source | WASAPI loopback (easy) | Screen-capture permission + CoreAudio tap (hard; known work) |
| Paste | clipboard (`wl-copy`) + Hyprland IPC `send_shortcut` or uinput chord (`STENO_CHORD`, shift-aware) | `SendInput` (or uinput-equivalents) | CGEvent (requires Accessibility permission) |
| Global hotkey | Compositor bind → exec binary → single-instance unix socket (Hyprland `hl.bind`; X11: XRecord) | `RegisterHotKey` | Carbon hotkeys (existing Go lib) |
| Autostart | systemd **user** unit | scheduled task / startup folder | LaunchAgent |

## Architecture

One resident dictation bar, one dashboard app, one CLI and one ASR worker.
The Wails dashboard owns the resident bar (model warm, control socket up) and
the compact meeting bar; the bar owns dictation capture, live preview and
paste. There is no top-level steno daemon; control flows over
`livecontrol`/socket IPC.

```
steno/
├── cmd/{steno,steno-asr-worker}/ # CLI + Vulkan/CPU ASR worker
├── steno.go                   # root package: interfaces ONLY (Transcriber, Engine, Notifier)
├── engine/{parakeet,whispercpp}/   # ASR engines; call sys/ only
├── sys/whispercpp/            # THE ONLY CGO in the repo (whisper.cpp / ggml bindings)
├── internal/
│   ├── audio/                 # capture facades (mic + system loopback), VAD, chunker
│   ├── paste/                 # per-OS text delivery
│   ├── hotkey/                # per-OS hotkey seams
│   ├── asr/                   # Transcriber impls wiring engines + cloud providers
│   ├── llm/                   # BYOK profile client (OpenAI-compatible; CF Gateway = a profile)
│   ├── agent/                 # agent mode: spawn pi per deep task (MCP tools available)
│   ├── meetings/              # session lifecycle, channel labels, transcripts, notes
│   ├── ingest/                # auto-school Ingest v2 client + resumable disk queue
│   ├── store/                 # SQLite (modernc.org/sqlite - pure Go) history
│   ├── events/                # internal event bus → SSE
│   ├── httpapi/               # localhost API (OpenAI-compatible routes + SSE + control)
│   └── config/                # config load + JSON schema (CI sync test)
├── test/                      # shared fakes (fake engine) + golden audio fixtures
└── panel/                     # Wails app (retarget of meeting-copilot), thin client
```

Rules inherited from researched standards:

- **cgo exists only in `sys/`**, quarantined; engines and everything above call
  bindings only. Pure client/tool builds: `CGO_ENABLED=0`.
- **Root package holds interfaces only.**
- **Config**: single JSON file + shipped JSON Schema (draft 2020-12) at
  `config/config.schema.json`, with a reflection test keeping schema and structs
  in lockstep. Models in `$XDG_DATA_HOME/steno/`, runtime artifacts in
  `$XDG_RUNTIME_DIR/steno/`, config in `~/.config/steno/config.json`
  (`$schema` key for IDE completion). Precedence: defaults, file, then nested
  scalar `STENO__SECTION__KEY` env overrides. Secrets (LLM keys, ingest token)
  resolve from the OS keyring; the config file holds references, not values.
- **Logging**: `slog` → stderr, systemd user unit captures to journald.
  `--debug` flag. No emojis in logs.
- **Testing**: fake `Transcriber`/`Engine` behind the interfaces; committed
  golden audio fixtures with expected text; tests never touch user config,
  systemd, network, or the keyring.
- **Releases**: goreleaser, version via ldflags `-X main.GitTag=$(git describe)`,
  SHA256SUMS per release, AUR `steno` + `steno-git`, Conventional Commits.
- **License**: MIT.

## Flows

### Dictation (phase 1 - hyprwhspr/hyprwhspr-rs replacement)

Hotkey (toggle or push-to-talk) → capture mic → fast VAD trim → Transcriber
(default: local Parakeet TDT 0.6b v3, in-process engine; model stays loaded,
idle unload timer) → optional LLM cleanup profile → deliver: set clipboard +
paste into focused window (per-OS paste facade; shift-aware per app on
Hyprland). Double-tap hotkey = hands-free latch. Dictation history persists in
SQLite (searchable, re-copyable).

### Meetings (phase 2 - auto-school-recorder v2 capture+ingest role)

Dual capture: mic channel + system loopback channel (labelled `Me` vs
`other(s)` - channel-based speaker labels; no clustering diarization in v1).
VAD → chunked ASR (5–10s windows, 1s overlap) → live transcript segments on
the event bus → SSE. Session lifecycle: `meeting.started` … `meeting.ended`;
panel wipes per session; recordings and transcript persist in SQLite.

Auto-school submission is **derived-first**: local ASR produces the transcript;
`POST /api/ingest/session` ships transcript/notes/timeline (media optional,
the web app renders transcripts without media, and `storage.backend = none` is
a supported owner setting). `POST /api/ingest/reprocess` kicks core-side
generators (notes/deadlines/checklists/embed). Media shipping (webm/ogg via
`POST /api/ingest/media`) is per-session config. All ops idempotent; failures
land on a resumable disk queue (`pending-uploads.jsonl`) replayed on boot,
at-least-once is safe by contract.

### AI layer (text)

- **BYOK profiles**: named OpenAI-compatible endpoints (URL/key/model), one per
  feature assignment (dictation cleanup, meeting notes, copilot quick
  answers). CF AI Gateway (REST API,
  `api.cloudflare.com/client/v4/accounts/{acct}/ai/v1/...`, `cf-aig-*`
  headers) is just another profile - recommended for managed flow and
  resilience routing, not for latency-sensitive dictation (exact-match-only
  caching, extra hop, always-logged metadata under Unified Billing).
- **Agent mode**: pi spawned **per deep task** (`pi -p --no-prompt-templates`)
  with MCP tools available (notes scope, web, OpenWhisper history) - the
  proven meeting-copilot deep path, generalized. No resident agent daemon.
- **Focus mode**: the scope concept - pick a folder/files; quick answers search
  only within scope; agent answers get the scope injected as grounding.
- STT never routes through any gateway: local engines or direct STT providers.

## Local API (what the panel and copilot consume)

- OpenAI-compatible-ish control surface on `127.0.0.1` (port in config):
  `GET /v1/status`, `POST /v1/dictate/start|stop`, `POST /v1/meet/start|stop`,
  `GET /v1/meet/live`, `GET /v1/history?q=`, scope set/get, profile list.
- `GET /v1/events` - SSE, one-way: `session.started`, `session.segments`
  (batched rows: `{speaker, text, t0, t1}`), `session.ended`,
  `dictation.completed`, `events.gap`. `Last-Event-ID` replay; bounded buffer.
- Single-instance: second launch toggles panel visibility (unix socket in
  `$XDG_RUNTIME_DIR`).

## Ingest v2 contract (auto-school)

| Call | When | Notes |
| --- | --- | --- |
| `POST /api/ingest/sessions` | capture start + every stage change | idempotent upsert on `(course, stem, owner)`; doubles as progress |
| `POST /api/ingest/session` | after local transcription | derived data: transcript, notes, timeline, deadlines (media optional) |
| `POST /api/ingest/media` | per closed segment (if media shipping on) | streaming multipart, raw webm/ogg → owner storage binding |
| `POST /api/ingest/reprocess` | after derived submit | kick core generators: notes / deadlines / checklists / embed |
| `POST /api/ingest/events` | activity feed | best-effort, never queued |

Auth: per-user ingest token, Bearer. Retries then resumable disk queue; replay
safe (all server ops are idempotent upserts).

## Phasing & acceptance

**Phase 1 - dictation.** Hotkey + VAD + local Parakeet + paste working on
Hyprland; one cleanup profile; history. Acceptance: replace hyprwhspr for a
full day, no regressions you miss.

**Phase 2 - meetings (local core).** Dual capture, chunked ASR, channel
labels, SQLite + recordings, notes. Acceptance: attend a lecture/meeting,
capture locally, transcript + notes saved and usable without network.

**Later - auto-school integration.** Derived-first ingest with resumable queue
and auth seam. Acceptance: transcript + notes appear in the auto-school web
app without shipping media. Intentionally deferred; core steno does not
depend on auto-school.

**Phase 3 - live + polish.** SSE live transcript → panel (retarget
meeting-copilot), notes profiles, MCP server (history/transcripts; only the
surface the copilot needs), macOS/Windows facades implemented, CF Gateway
profile for resilience.

## v1 scope

**IN**: dictation (toggle + push-to-talk, VAD, paste, cleanup profiles,
history); meetings (dual capture, chunked ASR, channel labels, live
transcript, session wipe, SQLite history, recordings, LLM notes); panel;
local API; MCP if cheap.

**OUT (roadmap/later)**: auto-school Ingest v2 client + resumable queue and
auth seam; dashboard/guest links, walkthroughs, plugins, webhooks,
managed-config provisioning channel, Teams auto-join (stays on recorder v1),
beyond-contract cloud sync (R2/Garage backup, multi-device panel state),
auto-updates.

## Decisions log (grill, 2026-12-15)

1. All major OSes are supported targets. Linux ships first, facades from day one.
2. Name: `steno` (stenographer), standalone repo, "auto-school-recorder v2" by description, family by contract.
3. Derived-first ingest, media optional per config, resumable queue, at-least-once safe.
4. Channel-based speaker labels in v1 (mic = `Me`), clustering diarization optional later (go-whisper tdrz).
5. AI layer = BYOK profiles + per-call pi agent mode + focus/scope, no resident agent.
6. CF AI Gateway: personal v1 = optional profile. Managed flow = admin-configured, credit-metered (roadmap persona). STT never via gateway.
7. Teams auto-join stays on recorder v1, not rebuilt in v1.
8. Recorder v1 remains untouched until steno phase 2 passes its acceptance run.

## Research

- [CF AI Gateway integration notes](research/cf-ai-gateway-notes.md) - endpoints, auth, caching limits, pricing, Go pattern, when-to-use.
- [Go speech standards cheat-sheet](research/go-speech-standards-cheatsheet.md) - layout/config/logging/release/cgo/API/testing/license from hyprwhspr, hyprwhspr-rs, go-whisper, sherpa-onnx-go, speaches.
- Ingest v2 spec: `auto-school/docs/planning/recorder-decoupling-plan.md` §3. Recorder contract: `auto-school-recorder/README.md`.
