# Flatpak packaging (Linux + Hyprland beta)

Builds steno as a self-contained Flatpak: the app, the resident dictation
bar, CPU-only Parakeet and whisper libraries, wl-clipboard, and the
GNOME runtime's GTK/WebKitGTK and secret-tool. The model downloads on
first run from the app's Settings > Dictation card.

## Build and install locally

Requires flatpak and `org.flatpak.Builder` plus `org.gnome.Sdk//50` on the
build machine. From the repo root:

```bash
flatpak run --command=flatpak-builder org.flatpak.Builder \
  --force-clean --user --install --install-deps-from=flathub \
  build-flatpak packaging/flatpak/org.autoschool.Steno.yml
```

Run it:

```bash
flatpak run org.autoschool.Steno
```

## Hyprland setup

The sandbox cannot write your host Hyprland config, so after opening the
app go to Settings > Dictation and copy the bind and autostart lines it
shows into your Hyprland config, then reload Hyprland. You can also run:

```bash
flatpak run --command=steno org.autoschool.Steno hotkey --install
```

which prints the same lines.

## What is where

- Config: `~/.var/app/org.autoschool.Steno/config/steno/config.json`
- Models: `~/.var/app/org.autoschool.Steno/data/steno/models/`
- Runtime socket/log: sandbox `$XDG_RUNTIME_DIR/steno/`

The paste chord uses Hyprland IPC (`STENO_CHORD=compositor` by default in
Flatpak), so no `/dev/uinput` access is required.
