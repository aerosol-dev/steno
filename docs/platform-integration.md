# Platform integration

How steno integrates with the desktop and OS it runs on: hotkey setup,
autostart, and where files live. The dashboard (the steno app) is the entry
point on every platform. Opening it warms the resident dictation bar
(hidden, model loaded), so the hotkey works while the app is running.

## Environment detection

`platform.Detect()` (package `steno/platform`) reports what the app is
running on. The Settings page uses it to pick the hotkey UI and the name of
the Super key.

| Field | Source | Examples |
| --- | --- | --- |
| `os` | `runtime.GOOS` | `linux`, `macos`, `windows` |
| `session` | `WAYLAND_DISPLAY`, `DISPLAY` (Linux) | `wayland`, `x11`, `quartz`, `win32` |
| `desktop` | `XDG_CURRENT_DESKTOP`, `HYPRLAND_INSTANCE_SIGNATURE` (Linux) | `Hyprland`, `Cinnamon`, `GNOME`, `KDE`, `XFCE`, `unknown` |
| `canAutoHotkey` | true when a runtime backend exists (Hyprland IPC, X11 key grab, Global Shortcuts portal) | Settings gets the editable hotkey + Apply button |
| `hotkeyBackend` | selected runtime mechanism | `Hyprland IPC`, `X11 key grab`, `Global Shortcuts portal` |
| `hotkeyNote` | setup or permission hint | fallback steps or first-use portal prompt |

Key names: the config stores `SUPER`, and the UI maps it per OS via
`platform.HotkeyDisplay`: `SUPER` on Linux, `WIN` on Windows, `CMD` on
macOS.

## Hotkey setup per desktop

The hotkey toggles dictation by calling the steno app's control socket. The
resident bar only exists while the steno app is open, so the app must be
running (at login or launched from the launcher).

### Runtime backends (Linux)

`steno` selects a backend automatically while the app is open, and Settings >
Dictation > Apply rebinds it and reports the selected backend or error.

| Environment | Hotkey | Paste chord |
| --- | --- | --- |
| Hyprland Wayland | Hyprland IPC `hl.bind` (preferred) | Hyprland IPC `send_shortcut`, with `uinput`/`wtype` fallbacks |
| X11 (KDE, GNOME, XFCE, Cinnamon, generic) | X11 `XGrabKey` on the root window | X11 XTEST extension (no `/dev/uinput` needed) |
| Non-Hyprland Wayland (GNOME, KDE, Sway, COSMIC) | Global Shortcuts portal (`org.freedesktop.portal.GlobalShortcuts`) | Remote Desktop portal `NotifyKeyboardKeysym` (`org.freedesktop.portal.RemoteDesktop`), with optional `wtype` fallback |

On non-Hyprland Wayland the desktop may ask for shortcut approval on first
bind and remote-control permission on first paste; approving once with
persistence avoids repeated prompts. If a portal is unavailable, Settings >
Dictation shows the error and the manual fallback command (`steno record`, or
`flatpak run --command=steno dev.aerosol.Steno record` inside Flatpak).

### Hyprland (Linux Wayland)

Automatic. While the steno app is open it binds the hotkey over Hyprland
IPC (`hl.bind`, removed on close), including inside Flatpak, so no host
config edit is needed. Set the hotkey in Settings > Dictation and click
Apply: this saves `config.hotkey` and re-binds at runtime. Host dev
`steno hotkey --install` writes only the managed overlay window-rule
block (dictation bar and meeting bar) into
`~/.config/hypr/dms/binds-user.lua`, removes legacy host launcher/icon/
autostart files, reloads Hyprland, then binds the hotkey. The dashboard
is intentionally absent from that block so Hyprland tiles it and floats
it by default; re-run the command after upgrading to drop old dashboard
float rules.

The dictation bar is a standalone GTK3 process. On the host it is a
layer-shell surface on the overlay layer with keyboard mode `NONE`. Inside
Flatpak, Hyprland's Wayland security-context policy hides
`zwlr_layer_shell_v1`, so auto mode falls back to a plain GTK window; the
static `steno-live` float/pin rule in the managed block remains for that
fallback and for X11. It deliberately omits `no_focus`, because Hyprland
excludes `no_focus` windows from input hit testing (the whole bar becomes
click-through); `no_initial_focus`, `no_follow_mouse`, `focus_on_activate =
false` and `suppress_event` keep the bar from stealing focus on show.

### X11 desktops

Automatic via X11 key grab while the steno app is open; paste uses XTEST,
so `/dev/uinput` is not required. Settings > Dictation > Apply rebinds the
shortcut and reports `X11 key grab`. The Flatpak exposes X11 through
`--socket=fallback-x11`.

### Non-Hyprland Wayland desktops

Automatic through the desktop portals where the compositor implements them:
Global Shortcuts for the hotkey, Remote Desktop for the paste chord. The
first bind/paste may show the desktop's approval dialog. Settings >
Dictation > Apply reports `Global Shortcuts portal` or the portal error.

### Manual fallback (all Linux desktops)

If automatic binding is unavailable, add a custom shortcut in desktop
settings (Cinnamon: Keyboard > Shortcuts > Custom Shortcuts; GNOME:
Settings > Keyboard > Custom Shortcuts; KDE: Keyboard > Shortcuts > Add >
Command; XFCE: Keyboard > Application Shortcuts; others: desktop shortcut
settings) that runs `steno record` or, inside Flatpak,
`flatpak run --command=steno dev.aerosol.Steno record`.

### macOS

Coming soon. The UI shows Cmd + Shift + D and hides the Apply button. The
native backend will use a global shortcut plus Cmd-based delivery.

### Windows

Windows 11 x64 is in beta. While steno is running, the dashboard binds
`SUPER + SHIFT + D` (shown as Win + Shift + D) with `RegisterHotKey` on a
dedicated message-loop thread. Settings > Dictation > Apply rebinds the
runtime hotkey and reports the Win32 backend or a clear error. Paste uses
Win32 clipboard plus `SendInput` (Ctrl+V, or Ctrl+Shift+V in recognized
terminal window classes). Meeting auto-detect matches top-level windows with
active WASAPI capture sessions, and notifications use tray balloons that
open the dashboard prompt. Install and test steps are in
[windows-testing.md](windows-testing.md).

## Login autostart

On Linux the daily install is Flatpak only, so the single app entry is
`dev.aerosol.Steno.desktop`. Login autostart is the Flatpak: either
create `~/.config/autostart/dev.aerosol.Steno.desktop` with
`Exec=flatpak run dev.aerosol.Steno` or copy the optional Hyprland
autostart line from Settings > Dictation. Opening the app warms the
resident dictation bar (hidden, model loaded). The bar is never
autostarted standalone. Host dev `steno hotkey --install` no longer writes
host launcher/autostart files (it removes old copies instead).

On Windows the MSI `Start with Windows` feature writes a per-user HKCU Run
entry that starts `steno-dashboard.exe` at login behind the same
app-opens-then-warms-bar lifecycle. macOS will use `LaunchAgents` later and
is not built yet.

## Data and model locations

Model paths are platform specific (`config.DefaultDataDir()`):

| OS | Data dir |
| --- | --- |
| Linux/BSD | `$XDG_DATA_HOME/steno` (fallback `~/.local/share/steno`) |
| macOS | `~/Library/Application Support/steno` |
| Windows | `%LOCALAPPDATA%\steno` |

Dictation models live under `<data dir>/models`. Config lives under
`os.UserConfigDir()`: `~/.config/steno/config.json` on Linux,
`~/Library/Application Support/steno/config.json` on macOS and
`%APPDATA%\steno\config.json` on Windows. Runtime state (socket, logs) lives
in `$XDG_RUNTIME_DIR/steno` on Linux and `%LOCALAPPDATA%\steno\run` on
Windows.

## Manual test matrix (Linux + Flatpak)

Use a fresh login or unlock to exercise the first-use permission paths, then
toggle dictation twice (start/stop) and paste into a text field and a
terminal. Record the desktop/session, backend reported by Apply, and paste
result.

| Environment | Hotkey backend | Paste backend | Status |
| --- | --- | --- | --- |
| Hyprland Wayland (host + Flatpak) | Hyprland IPC | Hyprland IPC (`compositor` in Flatpak) | Host layer-shell verified; Flatpak plain fallback verified |
| KDE Plasma X11 | X11 key grab | XTEST | Pending live run |
| GNOME X11 | X11 key grab | XTEST | Pending live run |
| Generic X11 (XFCE/Cinnamon/other) | X11 key grab | XTEST | Pending live run |
| KDE Plasma Wayland | Global Shortcuts portal | Remote Desktop portal | Pending live run |
| GNOME Wayland | Global Shortcuts portal | Remote Desktop portal | Pending live run |
| Sway/COSMIC Wayland | Global Shortcuts portal | Remote Desktop portal, then `wtype` if installed | Pending live run |
| Unsupported session | Manual shortcut note | Portal/wtype fallback error | Expected clear error |

Gated fake-portal tests exercise the D-Bus protocol flow without a desktop:
`dbus-run-session -- env STENO_PORTAL_TEST=1 go test -p 1 ./internal/hotkey ./internal/portalinput`.
They cover GlobalShortcuts request/session/Activated/Close flow, empty binding
rejection, RemoteDesktop persistence token and permission denial, and
NotifyKeyboardKeysym chord order.

Checklist for each row:

1. Open steno, Settings > Dictation. Confirm the environment/backend label.
2. Click Apply. Confirm success with the backend label, or a clear error.
3. Press the shortcut twice. Confirm recording starts and finishes.
4. Confirm text lands in a normal text field and in a terminal
   (`Ctrl+Shift+V` where the window class is known, otherwise `Ctrl+V`).
5. For portal backends, confirm the first-use dialog and that denying it
   leaves the transcript on the clipboard and shows an error.

## Current support status and portability gaps

Linux with Hyprland/Wayland is first-class and live-verified. Non-Hyprland
Linux backends are implemented and unit-tested with fakes, with the live
matrix above still to run on each desktop:

- Hotkey: Hyprland IPC (preferred), X11 `XGrabKey`, or Global Shortcuts
  portal.
- Paste chord: Hyprland IPC/uinput/wtype, X11 XTEST, or Remote Desktop
  portal/wtype.
- Bar: standalone GTK3; layer-shell on the host Hyprland path, plain GTK
  fallback on Flatpak/X11/non-layer-shell Wayland. Draggable from its
  six-dot grip with the compositor's native move on plain GTK windows
  (`xdg_toplevel.move` on Wayland, `_NET_WM_MOVERESIZE` on X11). During a
  native drag the bar sets a temporary `no_focus` property so Hyprland does
  not steal focus, and any focus handback temporarily sets
  `cursor:no_warps` around the focus dispatch so the pointer never warps.
  Host layer-shell uses the app-side grab and cursor loop. Position is saved in
  `$XDG_DATA_HOME/steno/bar-position.ini` and reset to top center from
  Settings > Dictation. On show it selects the focused Hyprland monitor
  and opens top center 100 px below the top unless a saved position exists on
  that monitor. Hyprland plain fallback reads geometry read-only while
  visible and saves once settled, and moves via `MoveWindow` only for show,
  monitor changes and reset (never during a drag). X11 plain fallback uses
  `gtk_window_move` for those explicit moves. Other Wayland compositors own
  placement, so no absolute position is saved or restored there.
- Clipboard: bar uses the in-process GTK clipboard on Wayland and X11;
  cliphist scrubbing is Hyprland-best-effort only.
- Focused window lookup and focus handback: Hyprland IPC on Hyprland and
  `_NET_ACTIVE_WINDOW`/`WM_CLASS` on X11. Non-Hyprland Wayland does not
  expose another window's class, so terminal detection falls back to Ctrl+V.
- Global hotkey manual fallback: xdg shortcut UI + `steno record` works
  anywhere the desktop lets users define custom commands.
- Packaging: Flatpak manifest is built and verified at
  `packaging/flatpak/dev.aerosol.Steno.yml` (GNOME 50 runtime, CPU
  engines, wl-clipboard, model download in the sandbox, no uinput).
  Build and run steps:
  [../packaging/flatpak/README.md](../packaging/flatpak/README.md). Inside
  Flatpak is the only app entry and runs the same runtime hotkey backends;
  Settings Dictation shows the optional login autostart line where the
  sandbox cannot write host config. Host `steno hotkey --install` writes
  overlay window rules only (the dashboard is a normal tiled window) and
  strips legacy host entries. See
  [research/flatpak-packaging.md](research/flatpak-packaging.md) and
  [plan-hyprland-ipc.md](plan-hyprland-ipc.md). Flathub publication and
  AppImage remain future work.
