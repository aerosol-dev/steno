# Layer-shell GTK spike

Standalone GTK3 prototype for the standalone dictation bar (`#37`, parent
`#9`). It uses `gtk-layer-shell` directly with no Wails or WebKit.

## Build

Requires the `gtk-layer-shell-0` pkg-config package (host package provides it;
Flatpak packaging gets its own module in `#40`).

```bash
cd panel
go build -o ../bin/steno-layershell-spike ./layershellspike
```

## Run

```bash
./bin/steno-layershell-spike                 # auto: layer-shell on Wayland, plain fallback otherwise
./bin/steno-layershell-spike -mode layer     # require zwlr_layer_shell_v1, fail if unsupported
./bin/steno-layershell-spike -mode plain     # force plain GTK window fallback
./bin/steno-layershell-spike -exit-after 3s  # auto-close for a scripted smoke test
```

On a successful layer-shell map, stdout reports the actual namespace, layer,
keyboard mode and protocol version, for example:

```text
starting: mode=layer supported=1 protocol=4
mapped: layer=3 namespace=steno keyboard=0 protocol=4
```

## Hyprland smoke checklist

- Run `-mode layer` on Hyprland. Confirm stdout reports `namespace=steno`,
  layer `3` (`GTK_LAYER_SHELL_LAYER_OVERLAY`), keyboard mode `0`
  (`GTK_LAYER_SHELL_KEYBOARD_MODE_NONE`) and a nonzero protocol version.
- Click Grow/Shrink. Confirm the surface expands downward and returns to the
  compact height without moving the top edge.
- Click Close. Confirm only the spike process exits and the compositor keeps
  the previously focused window focused while the surface is mapped.
- Run `-mode plain` on X11 and confirm the plain GTK fallback maps normally.
- Record the compositor/version and any quirks in `#37`.
