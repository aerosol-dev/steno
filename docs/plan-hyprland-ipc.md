# Plan: Hyprland IPC, Flatpak, Windows

Date: 2026-12-18. Status: plan for approval, not implemented yet.
This turns the Flatpak and Windows research into ordered, testable steps and
specifies the Hyprland IPC client that both the Flatpak route and general
Linux cleanup depend on.

Protocol facts below were verified against this machine's Hyprland 0.57.2
(Lua build) by speaking directly to the sockets, not through `hyprctl`.

## Why Hyprland IPC instead of `hyprctl`

`hyprctl` is a host binary that must be spawned per call. That blocks the
Flatpak sandbox (host binary not visible) and adds process-start latency to
focus, geometry and chord operations. Hyprland exposes two Unix sockets under
`$XDG_RUNTIME_DIR/hypr/<instance>/` that carry the same operations directly:

- `.socket.sock`: request/response (queries and dispatches)
- `.socket2.sock`: newline-delimited event stream (`event>>data`)

Verified on 0.57.2:

```
j/activewindow  -> JSON {"address":"0x...","class":"...","title":"...",
                        "at":[x,y],"size":[w,h],...}
j/monitors      -> JSON array with x, y, width, height, name, id, ...
j/clients       -> JSON array with address, class, at, size, workspace, ...
j/version       -> JSON {"version":"0.57.2", ...}

activewindow    -> human-readable text form (not used by the app)
dispatch hl.dsp.focus({ window = "address:0x..." })            -> ok
dispatch hl.dsp.send_shortcut({ mods = "CTRL", key = "v",
                                window = "address:0x..." })     -> ok
dispatch hl.dsp.focus({ window = "activewindow" })              -> ok (no-op)
dispatch hl.dsp.focus({ window = "address:0x0" })               -> warning: ... window not found
dispatch movecursor 0 0                                          -> error (classic syntax invalid on Lua build)
```

Key protocol details:

- Every request opens a connection and replies with a single response blob
  (JSON for `j/` queries, `ok` / `error: ...` / `warning: ...` for dispatch).
  No framing header. A read deadline and a body cap (for `j/clients`) are
  required.
- On this Lua build the `dispatch` argument is a Lua expression wrapped as
  `hl.dispatch(<argument>)`. Classic Hyprland builds take keyword arguments
  instead (`focuswindow address:0x...`, `sendshortcut CTRL, V, activewindow`).
  The client must speak both dialects and remember which one worked.
- `warning:` replies mean the command was parsed but did not take effect
  (for example window not found). Treat only exact `ok` as success.
- Monitors and clients carry screen geometry. That is everything
  `positionTopCenter`, `hyprMonitorFor` and paste target checks need.
- Event socket format is `event>>payload` per line (for example
  `activewindow>>class,title`). Not needed for the first migration, but the
  same package can add a subscriber later to avoid polling during focus
  verification.

## Recommended design: package `hyprland`

Public package at the repo root (`steno/hyprland`), like `platform`,
`paste` and `livecontrol`, because both the root module and the panel module
import it. Linux implementation plus a stub for other OSes so cross-compiles
keep working.

Files:

- `hyprland/hyprland.go`: shared types (`Window`, `Monitor`, `ClientWindow`,
  `Version`), sentinel errors (`ErrNotRunning`, `ErrUnsupported`), JSON
  structs limited to fields steno uses.
- `hyprland/client_linux.go`: instance discovery, socket transport,
  dialect handling, all methods.
- `hyprland/client_other.go`: `//go:build !linux`, every method returns
  `ErrUnsupported`.
- `hyprland/client_linux_test.go`: fake Unix-socket tests, no real
  compositor needed.

### API sketch

```go
package hyprland

type Window struct {
    Address string `json:"address"`
    Class   string `json:"class"`
    Title   string `json:"title"`
    At      [2]int `json:"at"`
    Size    [2]int `json:"size"`
}

type Monitor struct {
    ID     int    `json:"id"`
    Name   string `json:"name"`
    X      int    `json:"x"`
    Y      int    `json:"y"`
    Width  int    `json:"width"`
    Height int    `json:"height"`
}

type ClientWindow struct {
    Address string `json:"address"`
    Class   string `json:"class"`
    At      [2]int `json:"at"`
    Size    [2]int `json:"size"`
}

type Client struct { /* instance dir + cached dialect */ }

func New() (*Client, error)            // discovers the live instance
func (c *Client) ActiveWindow(ctx) (Window, error)
func (c *Client) Monitors(ctx) ([]Monitor, error)
func (c *Client) Clients(ctx) ([]ClientWindow, error)
func (c *Client) FocusWindow(ctx, address string) error
func (c *Client) SendShortcut(ctx, mods []string, key, window string) error
func (c *Client) Reload(ctx) error
```

`window` in `SendShortcut` is `"activewindow"` or `"address:0x..."`. `mods`
are logical names (`CTRL`, `SHIFT`, `ALT`, `SUPER`). `address` is validated
as `0x` plus hex digits before interpolation so Lua strings cannot be
injected.

Internals:

- **Instance discovery**: use `HYPRLAND_INSTANCE_SIGNATURE` if its directory
  exists under `$XDG_RUNTIME_DIR/hypr`; else pick the newest-mtime instance
  directory. Re-resolve once on dial failure (Hyprland restart). Cache the
  resolved path only while it works.
- **Transport**: for each call, `net.DialTimeout("unix", ..., 500ms)`, write
  the request, read until EOF or deadline (`min(ctx deadline, 2s)`) capped
  at a few MiB, close. One connection per call is fine (queries are tiny)
  and avoids shared-state bugs. All methods take `context.Context`.
- **Dialect handling**: start with the Lua form (current Hyprland):
  - focus: `dispatch hl.dsp.focus({ window = "address:<addr>" })`
  - chord: `dispatch hl.dsp.send_shortcut({ mods = "CTRL", key = "v", window = "address:<addr>" })`
  If the reply is an error containing Lua syntax failures or the classic
  dispatcher succeeds instead, switch and cache the classic dialect:
  - focus: `dispatch focuswindow address:<addr>`
  - chord: `dispatch sendshortcut CTRL, V, activewindow`
  Success is exactly trimmed `ok`. A dialect switch retries the one command
  once, then caches the result under a mutex.
- **Focus verification stays in the caller** (`paste.sendKeystroke`):
  fast path if `ActiveWindow().Address == target`, else `FocusWindow`,
  poll `ActiveWindow` up to 800ms, then `SendShortcut`. This preserves the
  anti-flicker behavior already proven in `paste/paste_linux.go`.
- **Reload**: request `reload` (same reply rule as dispatch). Used by
  `steno hotkey --install` / `--uninstall`.

### Migration map (replace every runtime `hyprctl` call)

| File | Current | New |
| --- | --- | --- |
| `paste/paste_linux.go` | `activeWindow` runs `hyprctl -j activewindow`; `FocusWindow` runs `hyprctl dispatch`; `sendChord` runs `hyprctl eval` | `hyprland.New()` once, call `ActiveWindow`, `FocusWindow`, `SendShortcut` |
| `paste/paste_linux.go` `sendKeystroke` | builds Lua strings and shells out, retries with sleeps | same flow using client methods, same timeouts and verification |
| `internal/clipboard/clipboard_linux.go` | `hyprEnv`, `modsList`, `upperAll`, `chordSyntax` cache, `hyprctl dispatch lua/legacy` fallback | `hyprland.SendShortcut(ctx, mods, "v", "activewindow")` fallback, delete the helper shelling |
| `panel/app.go` `hyprMonitorFor` | `hyprctl -j monitors`, `hyprctl -j clients` | `hyprland.Monitors`, `hyprland.Clients` |
| `cmd/steno/main.go` install/uninstall | `hotkey.ReloadEnv()`, `hyprctl reload` | `hyprland.Reload(ctx)` |
| `internal/hotkey/hotkey_linux.go` | `ReloadEnv`, signature probe | delete the reload helpers, keep bind file paths and writes |

After migration, `rg "hyprctl"` in runtime code should only match docs and
tests. `wl-copy` / `wl-paste` remain until the packaging step bundles them.

### Tests

- Fake Unix socket server in `client_linux_test.go`:
  - query JSON parses (`j/activewindow`, `j/monitors`, `j/clients`),
  - `dispatch` returns `ok`, `error:`, `warning: ... window not found`,
  - Lua dialect fails then classic succeeds, cached on the next call,
  - missing runtime dir returns `ErrNotRunning`,
  - context timeout and oversized/broken replies return errors, no leaks.
- Integration smoke test guarded by an env flag (`STENO_HYPR_TEST=1`) that
  runs queries and a focus no-op against the live socket.
- Keep existing `paste`, `live`, `uinput` tests green. No delivery path may
  send two chords: uinput and compositor chord remain mutually exclusive
  per call.

## Ordered steps

### Phase 0: Hyprland IPC client (first, unblocks Flatpak)

1. Add `hyprland` package (shared types, Linux client, other stub).
2. Add fake-socket unit tests covering both dialects and error replies.
3. Migrate `paste/paste_linux.go` and confirm live dictation end to end:
   focus hand-back, paste chord, terminal Ctrl+Shift+V, double-paste still
   absent.
4. Migrate `internal/clipboard` chord fallback, `panel` monitor lookup,
   `cmd/steno` reload; delete `hyprctl` exec helpers.
5. Add delivery transport selection for packaging: config/env knob
   (`STENO_CHORD=auto|uinput|compositor`, default auto = current uinput
   primary). Flatpak will force `compositor`.
6. Verify on Hyprland 0.57.2: hotkey cycle, focus switch between two
   windows, monitor placement on both screens, `steno hotkey --install`
   reload, no `hyprctl` processes appear during dictation.
7. Update docs (`AGENTS.md`, `docs/platform-integration.md`,
   `docs/live-preview.md`) to say Hyprland IPC instead of `hyprctl`.

Acceptance: same dictation behavior as `v0.1.0-beta.1`, zero runtime shell
calls to `hyprctl`, `go test ./...` and `golangci-lint run` green.

### Phase 1: self-contained packaging prep (landed 2026-12-18)

1. Portable rpath: build outputs should reference a relative
   `$ORIGIN/../lib` or `/app/lib` in packaging builds instead of the repo
   `third_party/toolchain` path. Keep the dev Makefile target unchanged.
2. Model resolution: check app data dir first, then bundled path, then
   download if missing (progress and checksum). For Flatpak, either
   `extra-data` at install or first-run download into
   `~/.var/app/<id>/data/steno/models`.
3. Bundle decisions from `docs/research/flatpak-packaging.md`:
   CPU-only Parakeet/whisper libraries, wl-clipboard, libsecret (or direct
   Secret Service client), model handling.
4. Flatpak mode detection (`FLATPAK_ID` set): hide host-writing actions
   (autostart writes, cliphist scrubbing), bind the hotkey at runtime over
   Hyprland IPC (`hl.bind` with `flatpak run --command=steno <id> record`,
   removed on app close), and show an optional copyable autostart line.
5. Build the manifest (GNOME runtime, Go SDK extension, CMake engine module,
   finish-args from the Flatpak doc) and run the verification checklist.

Acceptance: Flatpak runs on a clean Hyprland machine with no Go, no
whisper.cpp, no parakeet, no wl-clipboard installed on the host, and the
dictation cycle works using the Hyprland IPC chord with no `/dev/uinput`
access.

Implementation notes (verified):
- Makefile override knobs `CGO_INC`, `CGO_LIB`, `RPATH`, `WAILS_TAGS`.
  Flatpak builds with `/app` paths and `WAILS_TAGS=desktop,production,webkit2_41`
  (plain Wails window plus runtime `no_focus` rule; no gtk-layer-shell
  dependency).
- New `steno/model` package: `Resolve` (configured path, data dir, bundled
  `/app/share/steno/models`, ../share, /usr/share), `Artifact.Download`
  with SHA-256 verify, atomic rename and progress callback, `Exists`.
- Resident bar resolves the model path at startup; Settings Dictation card
  shows a Download model button when missing (Wails `model-progress`
  events stream percent/bytes), and `steno model download` does the same
  from the CLI. Success restarts the resident warm.
- `platform.Info` reports `flatpak` / `flatpakID`; Hyprland (host or
  Flatpak) reports `canAutoHotkey`. The dashboard binds the hotkey at
  runtime over Hyprland IPC on startup (`internal/hotkey.EnsureRuntimeBind`
  -> `hl.bind`, description `steno dictation (app)`), re-binds on Apply and
  clears it on shutdown; inside Flatpak the command is `flatpak run
  --command=steno <id> record`. The host installer no longer writes a
  static bind line (managed block is window rules only) and reloads then
  re-binds at runtime. Settings > Dictation in Flatpak shows an editable
  hotkey + Apply and an optional copyable `hl.on("hyprland.start", ...)`
  autostart line. `STENO_CHORD` defaults to `compositor` under Flatpak.
- Manifest at `packaging/flatpak/dev.aerosol.Steno.yml`: GNOME 50
  runtime (has GTK3, WebKitGTK 4.1, secret-tool, pw-record/parec,
  notify-send) + Go extension 25.08; CPU-only whisper/parakeet CMake
  module; wl-clipboard 2.3.0 module; steno modules with `--share=network`,
  `--filesystem=xdg-run/hypr`, `--filesystem=xdg-run/pipewire-0`,
  `--socket=pulseaudio`, `--talk-name=org.freedesktop.secrets`. Build
  steps in `packaging/flatpak/README.md`.
- Verified locally with `org.flatpak.Builder`: clean build and install,
  model downloaded inside the sandbox with matching SHA-256, dashboard
  opened, resident bar preloaded the model, `flatpak run --command=steno
  dev.aerosol.Steno record` captured audio and delivered through the
  Hyprland IPC chord with no `/dev/uinput`; hotkey runtime bind verified
  to appear on app start and clear on shutdown.

### Phase 2: Windows port

Follow `docs/research/windows-port.md`, in this order:

1. Compile skeleton: fix `audio/capture_other.go`, add `_windows.go` stubs
   and tag Linux-only panel code, get a Wails Windows build in CI that opens
   the dashboard.
2. Core loop: WASAPI capture + resample, RegisterHotKey loop in the
   dashboard, Win32 clipboard with Win+V exclusion, SendInput chord with
   terminal class detection, Credential Manager secrets, Run-key autostart,
   named-pipe (or AF_UNIX) control, Windows panel position/exit facade.
3. Engines and packaging: Windows Parakeet/ggml DLL builds in CI, cgo flags,
   model download, NSIS installer, WebView2 detection.
4. Polish: notifications, signing, optional GPU engine.

Acceptance: the same feature set as the Hyprland beta (dashboard, warm
resident bar, live preview, paste, cleanup opt-in) on Windows 10/11 x64.

### Later

- Dictation History deferred: no separate dictation store; the Phase 2
  meetings shared SQLite session store will hold sessions/segments/audio
  and can include dictations as a session kind later.
- X11/generic Wayland backends: reuse the new delivery transport seam and
  platform detection; Hyprland IPC is not used there.

## Out of scope / not planned yet

- Bundling Hyprland itself. Flatpak removes steno's dependencies, Hyprland
  remains the compositor requirement for this release line.
- Deep linking `hyprctl` compatibility beyond the two dialects above.
- Event-socket subscriptions until focus verification polling proves too
  slow in practice.

## Sources checked

- Live sockets in `/run/user/1000/hypr/<instance>/` on Hyprland 0.57.2
  (`.socket.sock`, `.socket2.sock`), verified 2026-12-18 with direct Python
  socket probes for queries, Lua dispatch replies and warning cases.
- Existing callsites: `paste/paste_linux.go`,
  `internal/clipboard/clipboard_linux.go`, `panel/app.go`,
  `cmd/steno/main.go`, `internal/hotkey/hotkey_linux.go`.
- Packaging constraints: `docs/research/flatpak-packaging.md`.
- Windows constraints: `docs/research/windows-port.md`.
