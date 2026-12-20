# Native GTK dictation bar

Standalone GTK3 layer-shell implementation of the resident dictation bar.
It uses the Wails-free `panel/bar` controller and is the shipped `steno-live`
dictation bar (replacing the old Wails/WebKit overlay).

## Build

```bash
make panel    # -> bin/steno-live
```

Requires `gtk+-3.0` and `gtk-layer-shell-0` pkg-config packages (already on
the host; the Flatpak manifest bundles gtk-layer-shell).

## Run

```bash
./bin/steno-live -mode auto       # layer-shell on Hyprland/wlroots, plain fallback otherwise
./bin/steno-live -mode layer      # require zwlr_layer_shell_v1
./bin/steno-live -mode plain      # force plain GTK window fallback
./bin/steno-live -preview         # scripted preview session, no capture/engine
```

Use `-device`, `-model` and `-language` to override resident options.

## Smoke checklist

- Start with `-preview -mode layer` on Hyprland. Confirm stdout reports
  `namespace=steno`, layer `3` (overlay), keyboard mode `0` (`NONE`) and
  the surface expands as the scripted transcript grows.
- Confirm the bar never takes keyboard focus from the focused app.
- Press the close button: during a session it cancels and hides, when idle
  it exits only the bar process.
- Run `-preview -mode plain` on X11 and confirm the same dark styling and
  plain-window fallback render correctly.
- With a real resident session, confirm live word reveal, level bars,
  elapsed timer, auto-scroll at the capped height, manual scroll respected,
  finish delivery and error/notification states.
