# Windows port research

Status: research notes and plan (2026-12-18). No Windows build is shipped.
Update: Phase 0 replaced `hyprctl` execs in panel/paste with the Linux-only
`steno/hyprland` IPC client (stubbed on other OSes). Windows still needs the
panel platform facade described below.
Scope: bring "everything that works currently" (v0.0.1-beta.1 feature set on
Linux/Hyprland) to Windows 10/11 x64: the steno app (Home + Settings), a warm
resident dictation bar with live preview, local Parakeet transcription,
clipboard + paste delivery, optional LLM cleanup, and login autostart.

## What works today that has to keep working

- Dashboard app (`steno-dashboard`) with Home (dictation toggle, hotkey
  display, open bar) and Settings (LLM cleanup with endpoint model fetch,
  dictation language/model, advanced, danger zone).
- Resident bar (`steno-live`) warmed on app start, hidden until a session,
  live preview + adaptive VAD + final decode, stage labels.
- Local Parakeet via cgo (`sys/parakeet`), optional whisper.cpp.
- Control protocol (`livecontrol`) between dashboard, hotkey command and bar.
- Clipboard save/set, single paste chord, restore after 10 seconds.
- Config (`config`), keyring secrets (`secrets`), LLM cleanup (`llm`),
  platform detection (`platform`), OpenWhisper-free local model paths.

## Current Windows readiness audit (from the repo)

The platform facade split exists (`_linux.go` / `_other.go`), so the shape is
right, but on Windows most files are stubs:

| Area | File today | Windows state |
| --- | --- | --- |
| Platform detection | `platform/platform_other.go` | returns `windows` / `win32`, maps `SUPER` to `WIN`, hotkey note says coming soon. Works. |
| Data/config dirs | `config/config.go` | `DefaultDataDir` uses `os.UserConfigDir` (`%AppData%\steno`), `DefaultConfigDir` likewise. Ready. |
| Audio capture | `audio/capture_other.go` | stub `ErrUnsupportedOS`, also has a compile bug on Windows (`undefined: os` in `sigInt`). Needs a real capture backend. |
| Hotkey | `internal/hotkey/hotkey_other.go`, `shortcuts_other.go` | installer is Hyprland-only and `cmd/steno` is Linux-oriented. On Windows the app itself should register a system hotkey while it is running. |
| Clipboard + delivery | `internal/clipboard/clipboard_other.go`, `paste/paste_other.go`, `uinput/uinput_other.go` | all stubs (`ErrUnsupportedOS`). Needs Win32 clipboard, focus/class lookup, SendInput paste, and clipboard history exclusion. |
| Secrets | `secrets/secrets_other.go` | stub. Needs Windows Credential Manager (`CredWriteW` / `CredReadW` / `CredDeleteW`). |
| Overlay UI | `panel/main.go`, `panel/app.go` | Wails v2 Windows works, but `panel/app.go` has Linux-only calls (`syscall.Kill`, signal 36, `hyprctl`, `isWayland`, layer shell, XDG runtime log path). Needs OS facades. `panel/main.go` always sets `Linux: &linux.Options`, harmless field but should be build-tagged. |
| Dashboard app | `panel/dashboard/*` | Wails app is mostly portable. `detach_other.go` is a no-op (need CREATE_NEW_PROCESS_GROUP / DETACHED_PROCESS), spawn logic uses `os/exec` sibling binaries (works if named `.exe`). |
| Resident control | `livecontrol` (`net.Listen("unix", ...)`) | Go on Windows 10+ supports AF_UNIX, but `XDG_RUNTIME_DIR` falls back to `os.TempDir()`. Better: named pipe `\\.\pipe\steno-live` or loopback TCP with a token file. |
| Engine cgo | `sys/parakeet/parakeet.go`, `sys/whispercpp/whispercpp.go` | link `-lparakeet` / `-lwhisper` with Linux `.so` files from `third_party/toolchain`. Needs Windows builds of whisper.cpp v1.9.5 Parakeet + ggml (MinGW import libs and DLLs, or static `.a`), plus CGO flags for Windows. |
| Models | config defaults | model path under `%AppData%\steno\models` already works, but no Windows downloader exists yet. |
| Autostart | `internal/hotkey/hotkey_linux.go` writes XDG autostart | needs `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` (or Startup folder `.lnk`) written by the app/installer. |
| Notifications | `panel/app.go` calls `notify-send` | Linux-only. Use a Windows toast if needed, or log + UI error only. |
| CLI | `cmd/steno` | `hotkey --install` is Hyprland-only (`runtime.GOOS != linux` errors). `record` currently only calls the control socket, so it can work on Windows if the socket path is platform-aware. |

A useful pre-check on this machine: `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...`
currently stops at `audio/capture_other.go` (`undefined: os`), then at cgo
packages (expected while cgo is disabled). There is no Windows build in CI.

## Proposed architecture

Keep the Wails v2 apps. Windows Wails uses WebView2, so the Linux GTK/WebKit
quirks (Vulkan-in-GTK segfault, signal ownership, layer-shell) disappear.
The process model stays the same: dashboard owns the resident bar, app opens
first and warms the bar, hotkey only works while the app runs.

### 1. Windows facades (replace the `_other.go` stubs)

Create `_windows.go` files behind `//go:build windows` for each package:

- **Audio capture (`audio/capture_windows.go`)**: WASAPI shared-mode capture
  via `github.com/moutend/go-wca` or a small miniaudio cgo wrapper. Capture
  is 48 kHz stereo float32 natively, so add a resample to 16 kHz mono s16le
  (or feed float to engine) to satisfy the existing `AudioFormat` contract.
  Select the default capture device and handle hot-plug by reopening. An
  alternative quick path is to bundle `ffmpeg`/`sox` and shell out, but that
  adds a 70 MB dependency and startup latency.
- **Global hotkey**: register `SUPER+SHIFT+D` (Win + Shift + D) in the
  dashboard process with `RegisterHotKey` (`user32.dll`, `MOD_WIN | MOD_SHIFT`,
  `VK_D`) on a dedicated `runtime.LockOSThread` message loop. Pressing it
  sends the same toggle to the resident bar over the live control channel.
  This matches the existing "hotkey only while the app is running" rule and
  avoids a separate hotkey daemon. The Settings Apply button is hidden on
  Windows (no compositor bind file), the current keycaps show Win + Shift + D.
- **Clipboard + delivery**:
  - save/restore with `OpenClipboard`, `GetClipboardData(CF_UNICODETEXT)`,
    `EmptyClipboard`, `SetClipboardData` via `x/sys/windows`.
  - stop the transcript flooding Win+V clipboard history by setting the
    `CanIncludeInClipboardHistory` (0) and
    `ExcludeClipboardContentFromMonitorProcessing` formats while the text is
    on the clipboard (Windows 10 1809+), restoring previous content after
    about 10 seconds.
  - focused window class via `GetForegroundWindow` + `GetClassNameW`.
    Terminal classes (`CASCADIA_HOSTING_WINDOW_CLASS`, `mintty`, `ConsoleWindowClass`)
    get Ctrl+Shift+V, everything else Ctrl+V.
  - paste chord with `SendInput` (Ctrl down, V down/up, Ctrl up). Keep the
    grace period (200 ms) before injecting so the hotkey modifiers are
    released first, same reason as Linux.
- **Secrets (`secrets/secrets_windows.go`)**: Credential Manager generic
  credentials, target `steno:llm:<profile>`, via `advapi32.dll`
  (`CredWriteW`, `CredReadW`, `CredDeleteW`). The dashboard key field keeps
  the current write-only behavior.
- **Panel platform facade**: split `panel/app.go` Linux calls into a small
  internal `overlay` facade: window position (use `runtime.WindowSetPosition`
  plus `GetMonitorInfo`/`GetCursorPos` or Wails screen API), monitor for a
  target window, log path (`%LOCALAPPDATA%\steno\run\live.log`), graceful
  exit (Wails `runtime.Quit` on Windows is safe, unlike GTK Linux), finish
  fallback signal (drop signal 36, control socket only).
- **Detach helper**: Windows `SysProcAttr{CreationFlags:
  CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS}` so the resident bar survives
  the dashboard restart and is not tied to the launcher console.
- **Control channel**: switch `livecontrol` to named pipe
  `\\.\pipe\steno-live` (or keep AF_UNIX on Win10+ with a per-user runtime
  dir under `%LOCALAPPDATA%\steno\run`). Named pipe is the more native shape.
- **Autostart**: write `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
  value `steno` pointing at `steno-dashboard.exe`, or a Startup folder entry.
  Installer and uninstaller handle it. Opening the app warms the bar hidden,
  same lifecycle as Linux.

### 2. Engine builds on Windows

`third_party/whisper.cpp` v1.9.5 (Parakeet + whisper + ggml) builds with
CMake on Windows using MSVC or MinGW. Two viable routes:

- **Cross-build from Linux** with `x86_64-w64-mingw32-gcc` (MSYS2 mingw-w64)
  and CMake toolchain, producing `libparakeet.dll.a` / `parakeet.dll` and
  `whisper.dll` plus ggml DLLs. Then `GOOS=windows GOARCH=amd64
  CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc go build`. Wails Windows builds
  also need the WebView2 loader and hopefully work with the same toolchain.
- **Native build on Windows CI** (`windows-latest` GitHub Actions) with MSVC
  and CGO, which is the path of least resistance for Wails + WebView2 +
  NSIS packaging, and avoids long mingw cgo link experiments.

Vulkan can stay optional: the app needs CPU Parakeet to match Linux behavior.
Windows WebView2 has no GTK process, so GPU Vulkan decode can be tried later,
but CPU-only Parakeet (about 90 ms for short clips on a 4080, still fast on
CPU) is the baseline. Bundle DLLs next to the exes. Model download on first
run or an installer component (same 637 MB model).

### 3. Packaging and release

- Wails NSIS installer (IDE-free build via `wails build -platform windows/amd64`)
  plus a portable zip. Include `steno.exe`, `steno-live.exe`,
  `steno-dashboard.exe`, engine DLLs, WebView2 bootstrapper or check, and
  model path.
- WebView2 Runtime ships with Windows 11 and is present on most Windows 10
  machines but not guaranteed. Detect and offer Microsoft's Evergreen
  bootstrapper on install, or document the runtime requirement.
- Code signing is a later distribution concern (SmartScreen); unsigned beta
  is fine for internal testing.
- GitHub Actions matrix: Linux (existing) + `windows-latest` build job.
- Keep the CLI (`steno.exe record`) as the hotkey target or call the control
  pipe directly from the dashboard hotkey handler. Both are easy once the
  channel is platform-aware.

## Phasing and effort

1. **Compile skeleton (small)**: fix `audio/capture_other.go` `os` import,
   add `_windows.go` stubs so `GOOS=windows` builds the dashboard and CLI
   (no audio/delivery yet), build Wails Windows app in CI, confirm it opens.
2. **Core dictation loop (medium-large)**: WASAPI capture, Win32 clipboard,
   SendInput paste chord, window class detection, RegisterHotKey loop,
   Credential Manager secrets, named pipe control, panel platform facade.
3. **Engines + packaging (medium)**: Windows Parakeet/whisper DLL builds in
   CI, CGO flags, model download, NSIS installer, Run-key autostart, settings
   Apply hidden and Win + Shift + D shown.
4. **Polish**: toast notifications for errors, clipboard history exclusion,
   terminal class list tuning, optional Vulkan GPU engine, signing.

Everything in the current UI (settings, LLM cleanup, model fetch, live
preview logic, config schema, wall of danger-zone knobs) is pure Go and
should work on Windows once the platform packages land.

## What is verified vs assumed

- Verified in this repo: absence of Windows implementations (`*_other.go`
  stubs), Linux-only imports in panel/app and cmd/steno, targets and cgo link
  style in Makefile, config data dir already OS-aware, platform detection
  already reports `windows` and `Win`.
- Assumed and to verify on a real Windows runner: WebView2/Wails
  transparency and frameless behavior, whether `net.Listen("unix")` is good
  enough vs named pipes, exact WASAPI latency, MSVC vs mingw cgo link of the
  vendored Parakeet libs.

## Sources

- Wails v2 Windows options and build: https://wails.io/docs/reference/options (confirm current docs)
- WebView2 distribution: https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution
- RegisterHotKey: https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-registerhotkey
- SendInput: https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-sendinput
- Clipboard formats (CanIncludeInClipboardHistory): https://learn.microsoft.com/en-us/windows/win32/dataxchg/clipboard-formats
- Windows Credential Manager API: https://learn.microsoft.com/en-us/windows/win32/api/wincred/
- WASAPI capture: https://learn.microsoft.com/en-us/windows/win32/coreaudio/capturing-a-stream (or go-wca)
- Current code: `platform/platform_other.go`, `audio/capture_other.go`, `paste/paste_other.go`, `uinput/uinput_other.go`, `internal/clipboard/clipboard_other.go`, `secrets/secrets_other.go`, `panel/app.go`, `cmd/steno/main.go`, `third_party/PIN.md`
