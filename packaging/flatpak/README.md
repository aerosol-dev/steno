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
  build-flatpak packaging/flatpak/org.autoschool.Steno.yml
```

Run it:

```bash
flatpak run org.autoschool.Steno
```

## Hyprland setup

No bind config edit is needed: while the steno app is open it binds the
hotkey over Hyprland IPC (and removes it when the app closes), so the
shortcut works out of the box inside the Flatpak sandbox. You can change
the hotkey in Settings > Dictation and click Apply.

To start the app at login, add the autostart line shown in Settings >
Dictation to your Hyprland config, create
`~/.config/autostart/org.autoschool.Steno.desktop` with
`Exec=flatpak run org.autoschool.Steno` (the sandbox cannot write host
config), or run:

```bash
flatpak run --command=steno org.autoschool.Steno hotkey --install
```

which binds the hotkey for the current session and prints the optional
autostart line.

## What is where

- Config: `~/.var/app/org.autoschool.Steno/config/steno/config.json`
- Models: `~/.var/app/org.autoschool.Steno/data/steno/models/`
- Runtime socket/log: sandbox `$XDG_RUNTIME_DIR/steno/`

The paste chord uses Hyprland IPC (`STENO_CHORD=compositor` by default in
Flatpak), so no `/dev/uinput` access is required.
