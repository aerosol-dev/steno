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
| `canAutoHotkey` | true only on Hyprland | Hyprland gets the editable hotkey + Apply button |
| `hotkeyNote` | per desktop/OS hint when `canAutoHotkey` is false | setup steps below |

Key names: the config stores `SUPER`, and the UI maps it per OS via
`platform.HotkeyDisplay`: `SUPER` on Linux, `WIN` on Windows, `CMD` on
macOS.

## Hotkey setup per desktop

The hotkey toggles dictation by running the CLI command `steno record`.
That command talks to the resident bar over the control socket, and the
resident bar only exists while the steno app is open. So the app must be
running (at login or launched from the launcher) for the hotkey to work.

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

### Cinnamon (Linux Mint)

1. Open System Settings > Keyboard > Shortcuts > Custom Shortcuts.
2. Add a custom shortcut with command `steno record`.
3. Assign the shortcut (for example Super + Shift + D).

### GNOME

1. Open Settings > Keyboard > Custom Shortcuts (or use
   `gnome-control-center keyboard` on older releases).
2. Add a custom shortcut with command `steno record`.
3. Assign Super + Shift + D.

### KDE Plasma

1. Open System Settings > Keyboard > Shortcuts, click Add > Command.
2. Command: `steno record`, assign Super + Shift + D.

### XFCE

1. Open Settings > Keyboard > Application Shortcuts.
2. Add command `steno record`, assign Super + Shift + D.

### Other Linux desktops (generic X11 or Wayland)

Add a custom shortcut in your desktop settings that runs `steno record`,
and assign Super + Shift + D.

### macOS

Coming soon. The UI shows Cmd + Shift + D and hides the Apply button. The
native backend will use a global shortcut plus Cmd-based delivery.

### Windows

Coming soon. The UI shows Win + Shift + D and hides the Apply button. The
native backend will use RegisterHotKey plus SendInput delivery.

## Login autostart

On Linux the daily install is Flatpak only, so the single app entry is
`dev.aerosol.Steno.desktop`. Login autostart is the Flatpak: either
create `~/.config/autostart/dev.aerosol.Steno.desktop` with
`Exec=flatpak run dev.aerosol.Steno` or copy the optional Hyprland
autostart line from Settings > Dictation. Opening the app warms the
resident dictation bar (hidden, model loaded). The bar is never
autostarted standalone. Host dev `steno hotkey --install` no longer writes
host launcher/autostart files (it removes old copies instead).

Other OSes will use their native startup mechanism (macOS `LaunchAgents`,
Windows Run key or Startup folder) behind the same app-opens-then-warms-bar
lifecycle. Those integrations are not built yet.

## Data and model locations

Model paths are platform specific (`config.DefaultDataDir()`):

| OS | Data dir |
| --- | --- |
| Linux/BSD | `$XDG_DATA_HOME/steno` (fallback `~/.local/share/steno`) |
| macOS | `~/Library/Application Support/steno` |
| Windows | `%AppData%\steno` |

Dictation models are `*.bin` files under `<data dir>/models`. The Settings
Dictation card scans that folder for the model dropdown. Config always lives
under `os.UserConfigDir()`: `~/.config/steno/config.json` on Linux,
`~/Library/Application Support/steno/config.json` on macOS,
`%AppData%\steno\config.json` on Windows. Runtime state (socket, logs)
follows `$XDG_RUNTIME_DIR/steno` on Linux.

## Current support status and portability gaps

Linux with Hyprland/Wayland is the first-class target today. The UI now
detects other environments and shows the right key names and instructions,
but several runtime pieces are still Hyprland-specific and are being
ported:

- Clipboard: `wl-copy`/`wl-paste` and `cliphist` today. X11 needs
  `xclip`/`xsel` and a different history manager (or no scrubbing).
- Paste chord: uinput (default) or Hyprland IPC `send_shortcut`
  (`STENO_CHORD=compositor` runs without `/dev/uinput`). X11 can use uinput
  (needs `/dev/uinput` write access, usually a udev rule) or `xdotool`.
- Focused window lookup and window positioning: Hyprland IPC sockets
  (`steno/hyprland`) today, no `hyprctl` spawns. X11 needs `xprop`/`xdotool`
  (or plain GTK placement).
- Global hotkey: xdg shortcut UI + `steno record` works anywhere the
  desktop lets users define custom commands (no grab code needed). A
  portal-based or XGrabKey path can follow later.
- Packaging: Flatpak manifest is built and verified at
  `packaging/flatpak/dev.aerosol.Steno.yml` (GNOME 50 runtime, CPU
  engines, wl-clipboard, model download in the sandbox, Hyprland IPC chord
  with no uinput). Build and run steps:
  [../packaging/flatpak/README.md](../packaging/flatpak/README.md). Inside
  Flatpak is the only app entry and binds the hotkey automatically over
  Hyprland IPC while the app is open; Settings Dictation shows only an
  optional copyable login autostart line because the sandbox cannot write
  host config. Host `steno hotkey --install` writes overlay window rules
  only (the dashboard is a normal tiled window) and strips legacy host
  entries. See
  [research/flatpak-packaging.md](research/flatpak-packaging.md) and
  [plan-hyprland-ipc.md](plan-hyprland-ipc.md). Flathub publication and
  X11 backends remain future work; AppImage is an alternate.
