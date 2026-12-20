# Flatpak packaging (Linux)

Builds steno as a self-contained Flatpak: the app, the resident dictation
bar (native GTK3 + gtk-layer-shell, no WebKit), Vulkan-enabled
Parakeet/whisper libraries, the separate `steno-asr-worker` process,
wl-clipboard, and the GNOME runtime's GTK/WebKitGTK and secret-tool. The model downloads on first run from the
app's Settings > Dictation card. Meetings run ASR in the worker process
(GPU via Vulkan when available, automatic CPU fallback otherwise) with
`--device=dri`; the GUI process itself never loads Vulkan.

## Install a prebuilt Flatpak

End users only need Flatpak. `org.gnome.Platform//50` is the runtime
dependency and Flatpak installs it automatically alongside the app. The
GNOME SDK is build-time only and is not required to run steno. The
Parakeet model is downloaded in Settings > Dictation on first use.

```bash
./packaging/flatpak/install.sh steno-x86_64.flatpak
# or
flatpak install --user --bundle steno-x86_64.flatpak
```

## Migrate from org.autoschool.Steno

Early beta bundles used app id `org.autoschool.Steno`. The current app id is
`dev.aerosol.Steno`. Close the old app, then run:

```bash
./packaging/flatpak/migrate-app-id.sh
```

The script copies `~/.var/app/org.autoschool.Steno/config` and `data` into
`~/.var/app/dev.aerosol.Steno`, rewrites model and engine paths in
`config.json`, moves `~/.config/autostart/org.autoschool.Steno.desktop` to
`dev.aerosol.Steno.desktop`, and refuses to run while the old app is open.
`install.sh` runs it automatically before installing the new bundle.
Update any manual Hyprland autostart line copied from Settings to
`flatpak run dev.aerosol.Steno`. Runtime hotkey binds are session-scoped and
clear when the old app closes.

After verifying the new app has config, models, meetings and notes, remove
the old app and its leftover data:

```bash
flatpak uninstall --user --delete-data org.autoschool.Steno
```

## Build a single-file bundle

From the repo root on a build machine:

```bash
make flatpak-deps
make flatpak-bundle     # -> dist/steno-x86_64.flatpak
make flatpak-install    # rebuild and install locally
```

## Build and install locally

Building from source requires `org.flatpak.Builder` plus
`org.gnome.Sdk//50` on the build machine (both are build dependencies, not
runtime requirements). From the repo root:

```bash
flatpak run org.flatpak.Builder \
  --force-clean --user --install --install-deps-from=flathub \
  build-flatpak packaging/flatpak/dev.aerosol.Steno.yml
```

Run it:

```bash
flatpak run dev.aerosol.Steno
```

## Desktop setup (Hyprland, X11, non-Hyprland Wayland)

No bind config edit is needed. While the steno app is open it binds the
hotkey at runtime and removes it when the app closes:

- **Hyprland**: Hyprland IPC runtime bind for the hotkey and a native GTK dictation bar. The host binary uses layer-shell; inside Flatpak Hyprland hides `zwlr_layer_shell_v1` from Wayland security-context clients, so the bar uses the plain GTK fallback and the static `steno-live` float/pin rule remains installed (no `no_focus`, which
  makes Hyprland click-through). `flatpak run --command=steno dev.aerosol.Steno hotkey --install` binds the hotkey for the current session and prints the optional Hyprland login autostart line.
- **X11**: X11 `XGrabKey` hotkey and XTEST paste chord. The Flatpak exposes X11 through `--socket=fallback-x11`.
- **Non-Hyprland Wayland** (GNOME, KDE, Sway, COSMIC): Global Shortcuts portal for the hotkey and Remote Desktop portal for the paste chord. The desktop may ask for shortcut and remote-control permission on first use.
- If a portal is unavailable, Settings > Dictation shows the error and manual fallback uses `flatpak run --command=steno dev.aerosol.Steno record`.

You can change the hotkey in Settings > Dictation and click Apply; the
status reports the selected backend or the portal error.

To start the app at login, create
`~/.config/autostart/dev.aerosol.Steno.desktop` with
`Exec=flatpak run dev.aerosol.Steno` (on Hyprland you can also copy the
optional autostart line shown in Settings > Dictation).

## Manual test matrix

Run each row with a fresh login or unlocked desktop, open steno, confirm
Settings > Dictation shows the expected environment/backend, click Apply,
then toggle dictation twice and paste into a text field and a terminal.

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

For portal rows, also verify the first-use permission dialog: accepting lets
dictation continue, denying leaves the transcript on the clipboard and
shows an error. For a terminal, verify the chord uses `Ctrl+Shift+V` where
the window class is known (Hyprland/X11), otherwise `Ctrl+V`.

## What is where

- Config: `~/.var/app/dev.aerosol.Steno/config/steno/config.json`
- Models: `~/.var/app/dev.aerosol.Steno/data/steno/models/`
- Runtime socket/log: sandbox `$XDG_RUNTIME_DIR/steno/`

The paste chord uses Hyprland IPC on Hyprland (`STENO_CHORD=compositor` by
default in Flatpak), XTEST on X11, or the Remote Desktop portal on
non-Hyprland Wayland, so no `/dev/uinput` access is required.
