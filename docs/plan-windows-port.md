# Windows 11 port plan

Status: proposed plan, no Windows build shipped yet.
Scope: bring the working dictation path to Windows 11 x64 and deliver a
testable `.msi`. Meetings, meeting detection and optional GPU decoding follow
after the first dictation milestone.

The Linux build stays the primary build. Nothing in this plan changes the
default Linux Makefile targets, Linux source paths or the Flatpak pipeline.

## Recommendation: one source tree, separate Windows build

Do not fork the repo or keep a second copy of steno for Windows.

Use the existing platform-facade pattern and put Windows code behind
`//go:build windows` files. Windows-specific packages and files are excluded
from the Linux build by Go's build tags, so they add no compile time, cgo
flags or dependencies to Linux binaries.

Add a separate Windows build path instead of folding Windows into `make`:

- `panel/winbar/` is the Windows dictation bar, a small Wails/WebView2 app
  using the existing Wails-free `panel/bar.Controller`. Linux keeps its
  native GTK bar in `panel/livebar/`, untouched.
- `packaging/windows/` owns the Windows build scripts, WiX MSI definition,
  manifest and icon.
- `.github/workflows/windows.yml` builds and packages on a Windows runner.
- The existing Linux `Makefile` targets stay as they are. Linux CI continues
  to run `make test`, `make lint`, `make build`, `make panel` and
  `make dashboard`.

This gives one shared pipeline for VAD, live preview, cleanup, history and
meetings while keeping Windows-only imports out of Linux compilation.

## Current gaps found in the tree

- The non-Linux stubs currently have compile errors: `audio/capture_other.go`
  misses `os`, `paste/paste_other.go` redeclares `Paste` and
  `internal/hotkey/hotkey_other.go` refers to an undefined error. These must
  be fixed as the compile-skeleton step.
- `panel/livebar` is Linux-only GTK3 and cgo. It cannot and should not be
  compiled on Windows.
- `livecontrol`, `meetbar` and `dashboardinstance` use newline JSON over
  Unix-domain sockets. Go supports `AF_UNIX` on Windows 10/11, so the
  protocol can stay shared with a per-OS runtime-directory helper. Verify it
  in the skeleton phase. If stale socket cleanup is unreliable on Windows,
  replace only the listener transport with named pipes behind the same
  package API.
- The tray is a no-op off Linux. On Windows `BeforeClose` would hide the
  dashboard without a tray entry to restore it. Windows needs a real tray
  implementation before the hide-to-tray lifecycle is enabled.
- `internal/clipboard`, `paste`, `secrets`, `uinput`, `platform` and
  `notify` are Linux implementations or stubs today.
- Cross-platform paths and binary names need Windows handling: sibling binaries
  need `.exe`, runtime logs move from `$XDG_RUNTIME_DIR` to a Windows runtime
  directory, and config/data locations need to be explicit.
- The Parakeet and whisper.cpp libraries are Linux static builds in
  `third_party/toolchain`. Windows needs its own DLL build of the pinned
  `third_party/whisper.cpp` v1.9.5 source.

## Windows architecture decisions

### Process model and UI

Keep the same process model as Linux:

1. `steno-dashboard.exe` is the Wails desktop app. Opening it warms the
   resident dictation bar hidden and binds the global hotkey while open.
2. `steno-live.exe` is the resident bar process. On Windows it is a small
   hidden-by-default Wails window built in `panel/winbar`, driven by
   `panel/bar.Controller`.
3. `steno-meetbar.exe` stays the compact Wails meeting bar.
4. `steno.exe` remains the CLI and control command.
5. `steno-asr-worker.exe` remains the separate Vulkan/CPU worker process.

The Windows bar window is opaque, frameless, always on top and positioned
top-center on the active monitor. Use Wails/WebView2 only for rendering and
apply a `WS_EX_NOACTIVATE` window style so showing or dragging it does not
steal focus from the destination app. Drag moves the window, expansion grows
down to the cap like Linux, and `bar.PositionFile` keeps the saved position
in the Windows data directory. Do not try to port GTK layer-shell.

### Paths and exe names

- Config stays in `%APPDATA%\steno\config.json`.
- Data, models, the SQLite store, bar position and logs go under
  `%LOCALAPPDATA%\steno`. A 637 MB model should not live in the roaming
  AppData folder.
- Runtime control sockets live under `%LOCALAPPDATA%\steno\run`.
- Add a small platform helper for runtime directories and sibling binary
  names instead of scattering `runtime.GOOS` checks. Linux keeps its current
  XDG paths and binary names.

### Hotkey, tray and lifecycle

- `internal/hotkey/backend_windows.go` registers the configured shortcut
  with `RegisterHotKey` on a dedicated locked OS thread with a message loop.
  The dashboard owns the binding while open. Default `SUPER + SHIFT + D`
  displays as `Win + Shift + D`. `platform.Info` reports
  `CanAutoHotkey: true`.
- `tray/tray_windows.go` uses `Shell_NotifyIconW` with the steno icon,
  left-click to restore the dashboard, right-click menu with Open steno and
  Quit steno.
- `dashboardinstance/instance_windows.go` keeps the single-instance show
  socket protocol, using the Windows runtime directory.
- `panel/dashboard/detach_windows.go` uses detached/no-console process flags
  for helper processes.
- `panel/dashboard/lifecycle_windows.go` shuts down cleanly through Wails
  rather than killing the process from a background goroutine.

### Clipboard, paste and secrets

- Implement Win32 clipboard read/write and restore in
  `internal/clipboard/clipboard_windows.go`. While the transcript is on the
  clipboard, set the empty clipboard-history marker formats so Win+V history
  does not fill with dictations.
- `SendPasteChord` uses `SendInput`: Ctrl+V normally and Ctrl+Shift+V in
  terminals such as `CASCADIA_HOSTING_WINDOW_CLASS`, `ConsoleWindowClass`
  and `mintty`. Detect the focused window class with `GetForegroundWindow`
  and `GetClassNameW`.
- Do not spawn `wl-copy`, `pw-record` or other Linux tools on Windows.
- `secrets/secrets_windows.go` implements the existing `Get/Set/Delete` API
  with Windows Credential Manager generic credentials, target
  `steno:llm:<profile>`. The key is still write-only in the UI and never
  enters config or logs.

### Audio capture

Replace Windows stubs with a WASAPI implementation behind the existing
`audio.StartStream` contract (`ReadChunk`, `Stop`):

- Capture shared-mode microphone audio through a pure-Go WASAPI wrapper
  (for example `github.com/moutend/go-wca`) in
  `audio/capture_windows.go` and `audio/stream_windows.go`.
- Convert the shared-mode mix format (typically 48 kHz stereo float32) to
  the project wire format: 16 kHz mono signed 16-bit little-endian PCM.
- Enumerate WASAPI input and render endpoints for Settings. System audio
  loopback uses the render endpoint and is added in the meetings phase.
- Keep `audio/capture_linux.go` and its PipeWire/PulseAudio subprocess flow
  unchanged. Only the Windows build uses the WASAPI path.

### Engine and worker

Build the pinned `third_party/whisper.cpp` v1.9.5 source on the Windows
runner with MinGW-w64 and CMake:

- `BUILD_SHARED_LIBS=ON`, `GGML_VULKAN=OFF`, `WHISPER_BUILD_TESTS=OFF`,
  `WHISPER_BUILD_EXAMPLES=OFF`.
- Produce `parakeet.dll`, `whisper.dll` and the `ggml` runtime DLLs.
- Go cgo links against the MinGW import libraries with Windows-only
  `CGO_CFLAGS` and `CGO_LDFLAGS` in the Windows build script.
- Copy all required DLLs beside `steno-asr-worker.exe` and the GUI
  executables. Verify dependencies with `dumpbin`/`objdump` and a clean
  folder launch.
- Windows v1 is CPU-only. Vulkan GPU support can be added later after the
  Windows build is stable. Linux keeps its existing static toolchain and
  Flatpak build unchanged.
- Use the same MinGW-w64 GCC toolchain for whisper.cpp and Go cgo. Do not
  mix MSVC-built engine libraries with MinGW cgo import libraries unless a
  real link test proves it reliable.

Build Windows binaries on `windows-latest`, not as part of the Linux build.
The Windows workflow installs MinGW-w64/CMake/Ninja, builds the engine DLLs,
builds with Wails tags and `-H windowsgui` for GUI binaries, and runs the
Windows-only unit tests. Linux does not pay for any of this.
If cross-compiling from Linux later becomes useful, add it as a separate
optional target with mingw-w64. It should not change the default Linux
targets.

### MSI package

Use WiX Toolset on the Windows runner to produce a per-user MSI with no
admin prompt:

- install under `%LOCALAPPDATA%\Programs\steno`
- include `steno-dashboard.exe`, `steno-live.exe`, `steno-meetbar.exe`,
  `steno-asr-worker.exe`, `steno.exe`, engine DLLs, icon and manifest
- Start Menu shortcut named `steno` pointing at the dashboard
- optional `Start steno with Windows` feature writing the HKCU Run value
- stable `UpgradeCode`, major upgrade handling and ARP metadata
- uninstall removes program files and shortcuts but preserves config,
  history and models by default
- Windows 11 already ships the WebView2 Evergreen Runtime. The installer
  checks for it and points older Windows 10 machines to the Microsoft
  bootstrapper if missing.

MSI ProductVersion is numeric (`0.8.1.0` for `v0.8.1-beta.1`). The displayed
version can remain the beta string in ARP and the app.

Generate `.ico` from the existing steno SVG, add a Windows application
manifest with supported OS and DPI settings, and embed it with `windres`
in the GUI executables. Code signing is a later distribution step, so
SmartScreen warnings are expected for unsigned test builds.

## Phasing

### Phase 0: compile skeleton and CI

- Fix non-Linux compile blockers in the existing stubs.
- Add Windows stubs where needed so `GOOS=windows` builds the dashboard, CLI,
  worker and a minimal `panel/winbar` skeleton.
- Add `.github/workflows/windows.yml` with a Windows runner and upload a
  build artifact. Add a Linux CI job or keep the existing Linux build checks
  green.
- Verify `AF_UNIX` control channels and the single-instance socket on
  Windows 11, or switch the transport to named pipes behind the same API.
- Acceptance: Windows artifact builds, dashboard opens, Linux `make test`,
  `make lint`, `make build`, `make panel` and `make dashboard` are unchanged.

### Phase 1: working dictation on Windows 11

- Implement platform paths, `.exe` sibling lookup, Windows Credential
  Manager, Win32 clipboard and SendInput, terminal classes, RegisterHotKey,
  tray and clean shutdown.
- Build and ship engine DLLs and `steno-asr-worker.exe`.
- Implement WASAPI microphone capture and device enumeration.
- Build `panel/winbar` on `bar.Controller`, with hidden warm start, live
  transcript, level meter, timer, drag, position persistence, close/cancel
  and reset position.
- Point dashboard spawning at `steno-live.exe` and verify model loading from
  `%LOCALAPPDATA%\steno\models`.
- Acceptance on Windows 11: launch dashboard, bar warms hidden, Win+Shift+D
  starts and stops dictation, text pastes into Notepad and Windows Terminal,
  previous clipboard content restores, clipboard history stays clean,
  Settings saves a provider and key, LLM cleanup works, History saves
  locally, tray restores the dashboard and Quit stops the bar.

### Phase 2: MSI package

- Add `packaging/windows/steno.wxs`, icon/manifest assets and the WiX build
  step to the Windows workflow.
- Publish `steno-<version>-x64.msi` (and a portable zip) as workflow output
  and release asset.
- Test clean install, shortcut launch, optional startup, upgrade from the
  previous MSI and uninstall preserving user data on Windows 11.
- Acceptance: user can install the MSI on Windows 11, complete the Phase 1
  dictation checklist and uninstall cleanly.

### Phase 3: meetings and parity

- Add WASAPI loopback for system audio and endpoint pickers in Settings.
- Verify the existing meeting capture, chunked transcription, cleanup,
  notes, summaries, export and retry flows on Windows, including the Wails
  meeting bar and stop-from-bar path.
- Add Windows meeting detection only after core capture works.
- Add Windows toast notifications, tray prompt actions and optional
  diagnostics.
- Consider Vulkan GPU engine DLLs and code signing after the CPU build is
  stable.

## Build and test guardrails

- Every Windows-only file carries `//go:build windows` or lives in a
  Windows-only package. No Win32 import belongs in a shared Linux file.
- New dependencies used only by Windows are imported only from Windows
  files. `golang.org/x/sys/windows` is already present in the module graph.
- Shared code changes must keep Linux behavior identical. The only expected
  shared edits are small path, `.exe` suffix, platform-info and test seams.
- Linux CI must keep running the existing Makefile targets. Windows CI is a
  separate job and artifact.
- Manual Windows 11 checklist for each candidate MSI:
  - install, launch from Start Menu, warm bar hidden
  - Win+Shift+D into Notepad, Windows Terminal and a browser field
  - clipboard restore and Win+V history check
  - cancel, empty speech and failed model cases
  - Settings provider save, keyring persistence across restart, model
    download, history on/off
  - tray restore, hide to tray while recording, quit
  - upgrade and uninstall with config/data preserved
```
