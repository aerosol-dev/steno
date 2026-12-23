# steno

Local speech-to-text for Linux (Hyprland first) with a Windows 11 beta:
dictation and meetings. Press a hotkey, speak, and the text lands in the
window you were typing into. The model runs on your machine, so it works
offline and nothing you say is sent anywhere.

Go, MIT. App id `dev.aerosol.Steno`. ASR runs in a separate
`steno-asr-worker` process with Vulkan GPU when available and automatic CPU
fallback.

[Site](https://aerosol.dev/steno) · [Docs](https://docs.aerosol.dev/steno/install/) · [Releases](https://github.com/aerosol-dev/steno/releases) · [Design](DESIGN.md) · [Agents](AGENTS.md)

## Install

Daily install is the **Flatpak** on Linux, plus an `.msi` or portable `.zip`
on Windows 11. Everything is attached to
[GitHub releases](https://github.com/aerosol-dev/steno/releases).

```bash
./packaging/flatpak/install.sh steno-x86_64.flatpak
flatpak run dev.aerosol.Steno
```

The Parakeet model is not bundled. Download one in **Settings > Dictation** on
first run. See [Flatpak](#flatpak-beta-hyprland) and [Windows](#windows-beta)
for the details of each platform.

## Quick start

Open the **steno** app (the Home window). Opening it warms the resident
dictation bar (model loaded, hidden) so the hotkey is live. The bar only runs
while the app is running.

**Click into the destination window first** (the paste target is captured at
hotkey press), then:

```
Super+Shift+D    → start recording (bar appears)
speak
Super+Shift+D    → stop → transcribe (parakeet) → cleanup (optional) → paste
```

## What it does

- **Dictation.** Toggle, push-to-talk or hands-free. Delivery uses the
  in-process GTK clipboard plus a single paste chord (virtual keyboard,
  `internal/uinput`), then restores the previous clipboard and removes the
  transcript from cliphist.
- **Cleanup.** Settings > LLM cleanup can run the final transcript through an
  OpenAI-compatible model (BYOK, key in the OS keyring).
- **History.** Completed dictations newest first, with search, detail, raw
  versus cleaned toggle when they differ, copy and delete. Settings > History
  chooses off, on this device or cloud stub with local pending fallback.
- **Meetings.** Dual-channel capture, a live transcript timeline, notes and
  export. See [Meetings](#meetings-early-phase-2).
- **Settings.** LLM cleanup (model list fetched from the endpoint), dictation
  (hotkey per desktop, language, model picker with Auto and catalog
  downloads), History save mode, Meetings capture, Advanced (engine command,
  whisper path, debug, ASR mode stub), and the collapsed Danger zone (delivery
  grace, VAD sensitivity).

## Configuration

`~/.config/steno/config.json`, editable from Settings or by hand (hand edits
are honored on the next load). The schema is at
[`config/config.schema.json`](config/config.schema.json); add `"$schema"`
to `config.json` for editor completion.

Precedence is built-in defaults, then `~/.config/steno/config.json`, then
`STENO__SECTION__KEY` environment overrides (for example
`STENO__CLEANUP__ENABLED=1`, `STENO__DELIVERY__GRACE_MS=150`,
`STENO__ASR__DEVICE=cpu`). Nested scalar fields use their JSON names; unknown
fields, array overrides and malformed values fail on load. Removed legacy
keys `daemon`, `asr.deliver` and `asr.overlay` are ignored and dropped on the
next save.

```json
{
  "debug": false,
  "hotkey": "SUPER + SHIFT + D",
  "language": "en",
  "cleanup": { "enabled": false, "style": "professional", "summarize_bullets": false },
  "engine": { "command": "" },
  "asr": {
    "mode": "local",
    "dictation": "parakeet",
    "meetings": "parakeet",
    "device": "auto",
    "dictation_device": "auto",
    "meetings_device": "auto",
    "model": "auto",
    "parakeet_model_path": "/home/lochis/.local/share/steno/models/ggml-parakeet-tdt-0.6b-v3-q8_0.bin",
    "vad_sensitivity": 2.2
  },
  "meetings": { "microphone_device": "", "system_audio_device": "" },
  "history": { "mode": "local" },
  "delivery": { "grace_ms": 200 }
}
```

- `hotkey` - stored as `SUPER + SHIFT + D`. The UI maps SUPER to WIN on
  Windows and CMD on macOS.
- `engine.command` - optional batch CLI engine, must contain `{{.file}}`
  when set. Empty uses the built-in Parakeet worker. The resident bar runs
  Parakeet through `steno-asr-worker`.
- `asr.model` - `auto` (default) picks Parakeet Unified English for English
  and Parakeet v3 for other languages. Set a catalog id to force a model.
  Settings > Dictation lists the catalog, download state and Download/Delete
  buttons. `asr.parakeet_model_path` is the legacy `.bin` path and the auto
  fallback when the catalog GGUF is not downloaded yet.
- `asr.mode` - `local` today. `cloud` is a stub in the UI (coming soon).
- `asr.dictation_device` / `asr.meetings_device` - per-module inference
  backend (`auto`, `gpu` or `cpu`), selectable in **Settings > Dictation**
  and **Settings > Meetings**. `auto` uses GPU when available and falls back
  to CPU. `asr.device` is the fallback when a per-module value is empty.
- `asr.vad_sensitivity` - adaptive VAD threshold multiplier (1 to 6, default
  2.2).
- `meetings.microphone_device` - input source captured as `me` (empty =
  default microphone). `meetings.system_audio_device` - Pulse/PipeWire
  monitor source captured as `other` (empty = default output monitor). Both
  are selectable in Settings > Meetings.
- `history.mode` - `off`, `local` (default) or `cloud`. Cloud is a stub for
  now and falls back to a pending local row when unavailable.
- `delivery.grace_ms` - pause between finish and the paste chord (0 to 2000,
  default 200). `STENO_GRACE_MS` env still overrides.
- `cleanup` + `llm[]` - optional LLM cleanup profile. `cleanup.profile`
  names an actual `llm[]` entry and is empty until you add a provider in
  Settings > Cleanup. There is no implicit `cleanup` provider.
  `cleanup.style` is `professional` (default), `natural` (preserve wording)
  or `super_casual` (relaxed lowercase conversational tone).
  `cleanup.summarize_bullets` replaces dictation cleanup with a lossy short
  bullet summary and applies to dictation only, not meetings. API keys live
  in the OS keyring (`secret-tool`), never in the config file.
- `STENO_CHORD=auto|uinput|compositor` (env) picks the paste transport.
  `compositor` uses the Hyprland IPC chord only, no `/dev/uinput` access.

## Meetings (early Phase 2)

Local-first: everything is captured and stored on disk, no network or login.

```bash
./bin/steno meet capture -duration 5s -title "Test lecture"
```

Records the mic (`me`) and the configured system loopback output (`other`,
default: current output sink monitor) to two 16 kHz WAVs under the data dir,
stores a SQLite session row in `<data dir>/steno.db`, then runs final-pass
Parakeet ASR (VAD spans, 10s windows with 1s overlap) into channel-labelled
`segments`. Pick a specific output device in **Settings > Meetings**
(`meetings.system_audio_device` in config, empty = follow system default).
Meeting and dictation ASR run in a separate `steno-asr-worker` process
(GPU via Vulkan when available, CPU fallback otherwise), keeping the GUI
process off Vulkan. Choose `auto`, `gpu`, or `cpu` per module in Settings.

The sidebar **Meetings** page records and saves meetings locally: Start
meeting streams mic/system WAVs to disk while showing per-channel meters
and a live chronological transcript timeline (incremental, every ~2s);
Stop & save reuses committed live chunks, finalizes only the remaining
tail, deletes the temporary WAVs, and shows the saved meeting with its
transcript timeline, Export Markdown / Export text, retry transcription
when failed, and delete. Progress
and recording state are shown in the card badge and progress bar. Both
microphone and system audio output are selectable in Settings > Meetings.
Optional AI cleanup and notes toggles reuse the Settings > Cleanup AI
profile; notes render as styled Markdown and can be edited or regenerated.
Re-run saved ASR with
`flatpak run --command=steno dev.aerosol.Steno meet transcribe -session <id>`.
Details and the future auto-school ingest/auth seam:
[docs/meetings.md](docs/meetings.md).

## Flatpak (beta, Hyprland)

Install a prebuilt bundle (runtime `org.gnome.Platform//50` is pulled
automatically from Flathub):

```bash
./packaging/flatpak/install.sh steno-x86_64.flatpak
flatpak run dev.aerosol.Steno
```

Or with plain Flatpak:

```bash
flatpak install --user --bundle steno-x86_64.flatpak
```

Upgrading from `org.autoschool.Steno` (beta bundles before the app id swap):
close the old app and run `./packaging/flatpak/migrate-app-id.sh` before the
first launch of `dev.aerosol.Steno`. It copies config, SQLite meeting data
and models, rewrites config paths and moves the autostart entry.
`install.sh` runs it automatically. After verifying the new app, remove the
old one with `flatpak uninstall --user --delete-data org.autoschool.Steno`.

Build the bundle from source (build machine needs `org.flatpak.Builder` and
`org.gnome.Sdk//50`):

```bash
make flatpak-deps     # build-time deps only, not needed by end users
make flatpak-bundle   # writes dist/steno-x86_64.flatpak
make flatpak-install  # bundle + local install
```

Closing the dashboard hides it to the system tray. Left-click the tray
icon to reopen it, or use the tray menu to quit steno.

The Flatpak bundles the Vulkan-enabled Parakeet/whisper engines (with
automatic CPU fallback), the ASR worker, wl-clipboard and the model
downloader, uses the Hyprland IPC chord (no `/dev/uinput` access needed),
and binds the hotkey automatically over Hyprland IPC while the app is open
(no host config edit needed; Settings > Dictation shows an optional copy
line or autostart file `~/.config/autostart/dev.aerosol.Steno.desktop`
running `flatpak run dev.aerosol.Steno`). The Flatpak is the only
installed app entry: host `steno hotkey --install` writes only Hyprland
overlay window rules (dictation bar and meeting bar) and removes legacy
host launcher/autostart files. The dashboard is a normal tiled window. If
upgrading from an older install, re-run `./bin/steno hotkey --install`
once to replace the old managed block that forced the dashboard to float.
Model download from the CLI:
`flatpak run --command=steno dev.aerosol.Steno model download`.

`org.gnome.Platform//50` is the runtime dependency and Flatpak installs it
automatically when the app is installed from a prebuilt repo/bundle.
`org.gnome.Sdk//50` and `org.flatpak.Builder` are needed only to build the
Flatpak from source. The Parakeet model is not bundled: the app downloads it
on first use from Settings > Dictation.

## Windows (beta)

Windows 11 x64 tester builds are attached to GitHub releases as
`steno-<version>-x64.msi` (per-user install, no admin prompt) and
`steno-<version>-windows-x64.zip` (portable folder). Start `steno` from the
Start Menu or run `steno-dashboard.exe` from the unzipped folder.

- The resident dictation bar warms hidden and loads the selected model.
  Download a model in **Settings > Dictation** (`Auto` picks Unified English
  for English, Parakeet v3 otherwise). Models live in
  `%LOCALAPPDATA%\steno\models`.
- Press `Win + Shift + D` to start and stop dictation. Delivery uses the
  Win32 clipboard plus `SendInput` (Ctrl+V, Ctrl+Shift+V in recognized
  terminals), restores the previous clipboard and keeps Win+V history clean.
- Closing the dashboard hides it to the tray. Left-click the tray icon to
  restore it, or use the tray menu to quit steno.
- Config lives in `%APPDATA%\steno\config.json`, data, models and SQLite in
  `%LOCALAPPDATA%\steno`, runtime sockets and logs in
  `%LOCALAPPDATA%\steno\run`.
- Beta builds are unsigned, so Windows shows a SmartScreen warning on first
  launch: choose **More info** then **Run anyway**.
- Install steps, known limits and the manual test checklist are in
  [docs/windows-testing.md](docs/windows-testing.md).

Meeting auto-detect and notification-area balloons are available. Clicking a
meeting notification restores the dashboard, where Start meeting and Dismiss
live. Code signing is pending (#59).

## Other desktops and OSes

Linux with Hyprland/Wayland is the first-class live-verified target. On
other Linux desktops the app automatically uses X11 `XGrabKey` + XTEST on
X11, or the Global Shortcuts + Remote Desktop portals on non-Hyprland
Wayland where the desktop provides them. Settings > Dictation > Apply
reports the selected backend or a clear error, and falls back to manual
shortcut instructions when needed. macOS/Windows show Cmd/Win key names
marked coming soon. Full per-desktop instructions, the manual test matrix,
data/model locations per OS and current portability gaps are in
[docs/platform-integration.md](docs/platform-integration.md).

## Development

Dev source build:

```bash
make build      # bin/steno + bin/steno-asr-worker
make panel      # bin/steno-live (standalone GTK layer-shell dictation bar)
make dashboard  # bin/steno-dashboard + bin/steno-meetbar (Home + History + Meetings + Settings)
./bin/steno hotkey --install    # Hyprland overlay window rules only (Flatpak is the app entry)
```

Requires `third_party/toolchain/` (whisper.cpp plus the bundled
transcribe.cpp library, see [third_party/PIN.md](third_party/PIN.md)) and the
models in `~/.local/share/steno/models/`. Settings > Dictation downloads the
catalog models: Parakeet Unified English (default for English, streaming) or
Parakeet v3 (other languages).

### Rebuild after code changes

```bash
make build panel dashboard   # rebuild all binaries into bin/
```

- The compositor bind execs `bin/steno` directly, so **the next hotkey press
  automatically runs the new binary**. No install step.
- Stale processes: any recording child or overlay still running when you
  rebuild keeps executing OLD code until it finishes. If behavior looks
  stale: `pkill -x steno; pkill -x steno-live; pkill -x steno-dashboard`
  (kills any in-flight recording too).

### Dev loop (rebuild guarantees)

```bash
make dev          # terminal watcher: rebuilds all binaries ~1s after any .go save
make hooks        # one-time: prek hooks (golangci-lint + tests on every commit)
```

Full build-flow reference (targets, version stamping, churn checklist,
troubleshooting): [docs/dev-loop.md](docs/dev-loop.md).

- The watcher means you never test stale binaries. Save, wait for the
  "rebuilding" line, test. Install `entr` (`sudo pacman -S entr`) and the
  watcher upgrades to instant rebuilds automatically.
- `./bin/steno version` prints the build stamp for the binary you are running.
- Pre-commit runs vet + tests only (fast). Rebuilds live in `make dev`,
  not in hooks. Release packaging (goreleaser + CI) comes with phase 2.

### For agents and contributors

Read [AGENTS.md](AGENTS.md) before touching code: cgo quarantine rules,
the verify-after-build discipline, and reusable findings from debugging
this stack (hyprctl quirks, ABI encoding, kernel input events).

## Troubleshooting

| Symptom | Check |
| --- | --- |
| "could not focus target in time" | something stole focus (game running? click the destination again and retry) |
| "nothing heard" | mic captured silence - speak after the FIRST press, check default source (`pactl get-default-source`) |
| stale behavior after rebuild | stale processes: `pkill -x steno; pkill -x steno-live; pkill -x steno-dashboard` |
| transcript lost | `answers.log` + clipboard always hold the last one |

Source of truth for resident sessions: `/run/user/1000/steno/live.log`
(or the Flatpak runtime path).

## Docs

| Doc | What it covers |
| --- | --- |
| [docs.aerosol.dev/steno](https://docs.aerosol.dev/steno/install/) | Install, dictation, meetings, configuration, troubleshooting |
| [DESIGN.md](DESIGN.md) | Contracts and design decisions |
| [AGENTS.md](AGENTS.md) | The handbook for agents working in this repo |
| [docs/meetings.md](docs/meetings.md) | Meeting capture details and the auto-school seam |
| [docs/platform-integration.md](docs/platform-integration.md) | Per-desktop behavior and the test matrix |
| [docs/windows-testing.md](docs/windows-testing.md) | Windows install steps and known limits |
| [docs/dev-loop.md](docs/dev-loop.md) | Build targets, version stamping, churn checklist |

## License

MIT.
