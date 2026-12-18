# Flatpak packaging research

Status: implemented (2026-12-18). Manifest lives at
`packaging/flatpak/org.autoschool.Steno.yml`, build/run steps at
`packaging/flatpak/README.md`. Verified with org.flatpak.Builder:
CPU engines + wl-clipboard bundled, GNOME 50 runtime supplies GTK/WebKit,
secret-tool, pw-record/parec and notify-send, model downloads inside the
sandbox with SHA-256 check, the hotkey is bound at runtime over Hyprland
IPC while the app is open (no manual bind config edit), and dictation
delivers via the Hyprland IPC chord with no `/dev/uinput` permission. Remaining: Flathub publication
(public source URL, screenshots, appdata polish) and the X11/generic
compositor work.
Goal: a self-contained Flatpak for steno, the steno app (Home + Settings),
the resident dictation bar, both cgo engines, the Parakeet model download and
every runtime tool it shells out to, so a machine with no Go, no whisper.cpp
build and no parakeet install can run it.

Current release target remains Hyprland on Linux/Wayland (`v0.0.1-beta.1`).
A Flatpak does not remove the Hyprland requirement yet, it removes the
build-from-source and missing-tool requirements for steno itself.

## What has to be inside the app

From the current code, steno shells out to or links against:

| Piece | Used by | How it is used today | Flatpak plan |
| --- | --- | --- | --- |
| `libparakeet.so`, `libggml*.so`, `libwhisper.so` | `sys/parakeet`, `sys/whispercpp` cgo | dynamic link via `CGO_LDFLAGS`, rpath into `third_party/toolchain/lib` | build CPU-only libraries in the manifest, install to `/app/lib`, set `$ORIGIN` rpath, bundle |
| Parakeet q8 model (637 MB) | resident bar | file at `$XDG_DATA_HOME/steno/models/*.bin` | do not embed in the image: download at first run into the app data dir, or Flatpak `extra-data` at install time |
| `steno`, `steno-live`, `steno-dashboard` | user, Hyprland bind, resident | built Go/Wails binaries | build in Flatpak with the Go SDK extension, install to `/app/bin` |
| GTK3 + WebKitGTK 4.1 | Wails panel/dashboard | compiled with `webkit2_41` tag | provided by `org.gnome.Platform` if it ships `webkit2gtk-4.1`, otherwise add a webkitgtk module to the manifest (verify first) |
| `wl-copy`, `wl-paste` | `internal/clipboard` | clipboard set/save/restore | build `wl-clipboard` as a module inside the app |
| `cliphist` | `internal/clipboard` | delete transcript from clipboard history after 10 s | host-only clipboard manager, not available in sandbox. Either drop scrubbing in Flatpak (best-effort no-op) or call host via `flatpak-spawn --host cliphist` (extra permission) |
| `hyprctl` | `internal/clipboard`, `paste/paste_linux.go`, `panel/app.go` | focus lookup, send paste chord, monitor/window geometry, reload binds | do not bundle, talk to Hyprland IPC sockets directly (or host `flatpak-spawn`, see below) |
| `secret-tool` / libsecret | `secrets` (LLM cleanup key) | shell out to `secret-tool` | build libsecret module inside the app and add `--talk-name=org.freedesktop.secrets` (or switch to the Secret Service D-Bus API through the portal) |
| Hyprland config files | `steno hotkey --install` | writes `~/.config/hypr/...` binds, window rules, autostart | sandbox cannot write those paths by default. Either expose `~/.config/hypr` (read/write) or print the bind line and let the user add it (see permissions) |
| `/dev/uinput` | `uinput.PasteChord` | paste chord | cannot install udev rules from Flatpak. `--device=all` only forwards devices and cannot grant a privilege the user lacks on the host (`flatpak/flatpak#4137`). Either user must already have write access outside the sandbox, or replace the chord with Hyprland's own dispatcher / IPC |

The panel already runs the Parakeet engine CPU-only on Linux because Vulkan
inside the GTK/WebKit process segfaulted. A Flatpak CPU-only build avoids
needing the `org.freedesktop.Platform.GL` Vulkan driver extensions and GPU
ICD matching, which is simpler and matches what is tested today.

## Flatpak sandbox facts that shape the design

- Flatpak replaces `XDG_DATA_HOME`, `XDG_CONFIG_HOME`, `XDG_CACHE_HOME`,
  `XDG_STATE_HOME` with paths under `~/.var/app/<app-id>/` (`man flatpak-run`).
  The app config and models live there by default, so the existing
  `config.DefaultDataDir()` / `DefaultConfigDir()` code works unchanged.
- `$XDG_RUNTIME_DIR` is sandboxed as well. `--filesystem=xdg-run/...` exposes
  host runtime subdirectories, and `--filesystem=xdg-run` exposes the host
  runtime dir. Hyprland sockets live under
  `$XDG_RUNTIME_DIR/hypr/<instance>/.socket.sock` and `.socket2.sock`.
- `--device=all` forwards devices from the host but does not grant extra
  privileges (`flatpak/flatpak#4137`). If the host user cannot write
  `/dev/uinput` outside Flatpak, the sandbox cannot either. Installing a
  udev rule is a host action and outside Flatpak packaging.
- `--talk-name=org.freedesktop.Flatpak` plus `flatpak-spawn --host` can run
  host binaries such as `hyprctl` or the host `cliphist`. This is a strong
  permission and may be rejected by Flathub review. It does let the app keep
  the existing `hyprctl` calls without rewriting them.
- Network access is not granted by default. LLM cleanup and model download
  need `--share=network`.
- Wayland socket access needs `--socket=wayland` (and `--socket=fallback-x11`
  if X11 support is wanted before the X11 backends exist).
- Login autostart: Flatpak cannot write the host `~/.config/autostart`
  without exposing `xdg-config/autostart`, and `steno hotkey --install`
  cannot write Hyprland config without exposing the config directory. The
  app binds the hotkey at runtime over Hyprland IPC while open (`hl.bind`
  with `flatpak run --command=steno <app-id> record`, removed on close),
  so no bind config edit is needed; login autostart stays a documented
  copyable `hl.on("hyprland.start", ...)` snippet running
  `flatpak run <app-id>`.

## Proposed Flatpak shape

App ID suggestion: `org.autoschool.Steno` (reverse-DNS under the GitHub org).

Runtime suggestion: `org.gnome.Platform//48` + `org.gnome.Sdk//48` (GTK3 and
Wails fit the GNOME runtime). Verify whether the runtime exposes
`webkit2gtk-4.1` dev files for build. If not, add a webkitgtk module to the
manifest. Build uses `org.freedesktop.Sdk.Extension.golang` and the vendored
C++ toolchain sources built with CMake modules (CPU-only, `GGML_VULKAN=OFF`).

Draft manifest modules:

1. `parakeet-whisper` CMake module (from the pinned whisper.cpp v1.9.5
   submodule or a source archive), CPU-only static/shared libs installed to
   `/app/lib`.
2. `wl-clipboard` module (or a tiny static build of `wl-copy`/`wl-paste`).
3. `libsecret` module (only if `secret-tool` stays the key path, otherwise
   the D-Bus Secret Service client in Go replaces it).
4. `steno` Go module: build `steno`, `steno-live`, `steno-dashboard` with
   `-tags "desktop,production,webkit2_41"` and the Makefile cgo flags
   pointing at `/app/include` and `/app/lib`, install to `/app/bin`.
5. Desktop entry, icon, metainfo, license.
6. Optional `extra-data` model entry for
   `ggml-parakeet-tdt-0.6b-v3-q8_0.bin` (about 637 MB) or a first-run
   downloader in the app. `extra-data` downloads at install time, needs a
   fixed URL and sha256, and is fetched outside the sandbox.

Draft `finish-args`:

```yaml
finish-args:
  - --socket=wayland
  - --socket=fallback-x11
  - --share=ipc
  - --share=network                  # LLM cleanup and model download
  - --filesystem=xdg-run/hypr        # Hyprland control/event sockets (verify path)
  - --talk-name=org.freedesktop.secrets  # keyring for cleanup keys
  # optional, only if keeping shell-outs to host tools:
  # - --filesystem=xdg-config/hypr
  # - --filesystem=xdg-config/autostart
  # - --talk-name=org.freedesktop.Flatpak
  # - --device=all
```

The ordered implementation steps and the Hyprland IPC client design that this
doc depends on live in [../plan-hyprland-ipc.md](../plan-hyprland-ipc.md).

## Three integration decisions to make before a manifest lands

1. **Hyprland IPC instead of `hyprctl`** (recommended): write a small
   in-process client for the two Hyprland sockets (`.socket.sock` for
   commands, `.socket2.sock` for events) and expose it through the existing
   `paste` and panel geometry facades. This removes the need to call host
   binaries, fits the current Lua-Hyprland API (`hl.dsp.send_shortcut`,
   `hl.dsp.focus`), and also fixes the double-paste risk because only one
   delivery path exists. It is also a prerequisite for X11/generic work.
2. **Paste chord without uinput in Flatpak**: either rely on the Hyprland
   IPC `send_shortcut` chord (then uinput is only a non-Flatpak fallback), or
   document the host udev rule and add `--device=all`. Hyprland IPC is the
   zero-setup option for the Flatpak.
3. **Hotkey install and autostart**: inside the sandbox the Hyprland config
   is not writable by default. Options: bind at runtime over Hyprland IPC
   (`hl.bind`/`hl.unbind` via `eval`, session-scoped, no host writes),
   print copy-paste bind lines (`FLATPAK_ID` set), use
   `--filesystem=xdg-config/hypr` + direct Lua writes (riskier), or invoke
   host `hyprctl dispatch` and host autostart via `flatpak-spawn --host`
   (strong permission). Implemented: runtime `hl.bind` owned by the app
   while open, with an optional copyable login autostart line in Settings;
   no host filesystem writes.

## What this means for the "no dependencies installed" goal

Flatpak installs the runtime (GTK, WebKit, glibc, graphics libs), the two
engines and their C libraries, wl-clipboard, libsecret and steno itself. The
two things it cannot install for the user are:

- the Parakeet model file (637 MB, handled by download or `extra-data`), and
- host-side privileges such as `/dev/uinput` access or the Hyprland config
  bind (avoidable with Hyprland IPC and an in-UI bind copy).

So the full "install on any Hyprland machine and go" story is viable with
the IPC change, and the remaining host requirement is just Hyprland itself.

## Verification checklist for a first build

- Build inside `flatpak-builder` from a clean SDK, no network at runtime
  except LLM cleanup.
- Run on a machine without Go, cmake, whisper.cpp or parakeet installed.
- Test: dashboard opens, warms bar hidden, hotkey command from host
  (`flatpak run --command=steno <id> record`) toggles, live preview streams,
  paste lands, clipboard restore works, LLM cleanup reaches endpoint and
  saves key in keyring, model download/extradata path resolves.
- Test Hyprland IPC path directly against Lua-Hyprland 0.57.2 and check
  `/app` has no reference to `/mnt/dev/...` or `third_party/toolchain`.
- Check `flatpak run` runtime deps with `ldd` and ensure only `/app/lib` and
  runtime libs are referenced.

## Sources checked

- Flatpak manifests and build docs: https://docs.flatpak.org/en/latest/manifests.html
- Flatpak sandbox permissions: https://docs.flatpak.org/en/latest/sandbox-permissions.html
- `man flatpak-run` (environment overrides, `--filesystem`, `--device`, `--socket`, `--talk-name`) on this machine (Flatpak 1.x)
- Flatpak issue on `--device=all` and `/dev/uinput`: https://github.com/flatpak/flatpak/issues/4137
- Current repo paths: `Makefile`, `panel/main.go`, `panel/app.go`, `internal/clipboard/clipboard_linux.go`, `paste/paste_linux.go`, `uinput/uinput_linux.go`, `secrets/secrets_linux.go`, `config/config.go`, `livecontrol/livecontrol.go`, `third_party/PIN.md`
