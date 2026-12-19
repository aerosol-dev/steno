# Flatpak packaging (Linux + Hyprland beta)

Builds steno as a self-contained Flatpak: the app, the resident dictation
bar, Vulkan-enabled Parakeet/whisper libraries, the separate
`steno-asr-worker` process, wl-clipboard, and the GNOME runtime's
GTK/WebKitGTK and secret-tool. The model downloads on first run from the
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

## Hyprland setup

No bind config edit is needed: while the steno app is open it binds the
hotkey over Hyprland IPC (and removes it when the app closes), so the
shortcut works out of the box inside the Flatpak sandbox. You can change
the hotkey in Settings > Dictation and click Apply.

To start the app at login, add the autostart line shown in Settings >
Dictation to your Hyprland config, create
`~/.config/autostart/dev.aerosol.Steno.desktop` with
`Exec=flatpak run dev.aerosol.Steno` (the sandbox cannot write host
config), or run:

```bash
flatpak run --command=steno dev.aerosol.Steno hotkey --install
```

which binds the hotkey for the current session and prints the optional
autostart line.

## What is where

- Config: `~/.var/app/dev.aerosol.Steno/config/steno/config.json`
- Models: `~/.var/app/dev.aerosol.Steno/data/steno/models/`
- Runtime socket/log: sandbox `$XDG_RUNTIME_DIR/steno/`

The paste chord uses Hyprland IPC (`STENO_CHORD=compositor` by default in
Flatpak), so no `/dev/uinput` access is required.
