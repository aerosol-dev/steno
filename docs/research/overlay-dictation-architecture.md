# Overlay dictation architecture - how existing tools do it (verified Dec 2026)

Researched against primary sources (GitHub source + official docs) for steno's
phase-2 overlay rework. Every claim links its source; unverified claims are
flagged inline and collected at the end. Companion to the layout contracts in
[../../AGENTS.md](../../AGENTS.md#layout--the-contracts-that-matter).

Tools examined: goodroot/hyprwhspr, oddlama/whisper-overlay,
adilzhanY/OpenHyprWhisper, ErikReider/SwayOSD, ArtsyMacaw/wlogout,
MaxVerevkin/wlr-which-key, superwhisper (docs), Wispr Flow (docs),
Starmel/OpenSuperWhisper, chidiwilliams/buzz.

## 1. Process architecture: everyone is resident, nobody spawns per-dictation

| Tool | Overlay process | Lives how long | ASR process |
| --- | --- | --- | --- |
| [hyprwhspr](https://github.com/goodroot/hyprwhspr) | `mic-osd`, GTK4 + gtk4-layer-shell ([source](https://github.com/goodroot/hyprwhspr/blob/main/lib/mic_osd/window.py)) | Spawned once at service start in **daemon mode**, shown/hidden per dictation ([MicOSDRunner](https://github.com/goodroot/hyprwhspr/blob/main/lib/mic_osd/runner.py): "Spawns mic-osd once in daemon mode, then uses SIGUSR1/SIGUSR2 to show/hide. This eliminates subprocess spawn latency") | In-daemon (whisper/parakeet backends) |
| [whisper-overlay](https://github.com/oddlama/whisper-overlay) | the client itself, GTK4 + gtk-layer-shell ([app.rs](https://github.com/oddlama/whisper-overlay/blob/main/src/app.rs)) | Resident, started with the session ("adding `whisper-overlay overlay` as a startup command", [README](https://github.com/oddlama/whisper-overlay#quick-start)) | Separate `realtime-stt-server` on localhost:7007 (docker/systemd) |
| [OpenHyprWhisper](https://github.com/adilzhanY/OpenHyprWhisper) | Quickshell QML pill ([overlay.qml](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/quickshell/overlay.qml)) | Resident `qs -p overlay.qml`, spawned once, state watched from a file ([bin/ohw](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/bin/ohw): "atomic: the overlay watches this file"; `overlay_start` returns early if already running) | Warm `whisper-server` daemon holding VRAM ([README](https://github.com/adilzhanY/OpenHyprWhisper#one-keypress-four-moments)) |
| [SwayOSD](https://github.com/ErikReider/SwayOSD) (not dictation, but the same OSD problem) | GTK4 + gtk-layer-shell OSD window ([osd_window.rs](https://github.com/ErikReider/SwayOSD/blob/main/src/server/osd_window.rs)) | Resident server; `swayosd-client` is the short-lived side ([client](https://github.com/ErikReider/SwayOSD/blob/main/src/client/main.rs) talks DBus via zbus) | n/a |
| [superwhisper](https://superwhisper.com/docs/get-started/interface-rec-window.md) (macOS, closed) | recording window (AppKit) | Resident menu-bar app; window opens per dictation, closes on completion | In-app |
| [Wispr Flow](https://docs.wisprflow.ai/) (closed) | proprietary overlay | not verifiable | not verifiable |

Pattern: **one resident daemon (capture+ASR+control) + one resident overlay
process that is shown/hidden**, never a fresh process per dictation. Spawn
latency, GPU warm-up, and IPC teardown are all cited as reasons (hyprwhspr
runner comment above; OpenHyprWhisper's "warm daemon ~0.2s/sentence"
[README](https://github.com/adilzhanY/OpenHyprWhisper#one-keypress-four-moments)).
[whisper-overlay](https://github.com/oddlama/whisper-overlay#-whisper-overlay)
even splits ASR onto another machine because the overlay client is always up.

chidiwilliams/[buzz](https://github.com/chidiwilliams/buzz) is a batch
transcription app (file → text UI), no overlay/hotkey loop - not a pattern
source. ("buzzing" in the task brief read as this project; no dictation tool
named "buzzing" was found.)

### The loop, as implemented by the Wayland tools

```
compositor bind ──► CLI or FIFO write ──► resident daemon (start capture,
                                          show overlay, remember focus)
same bind again / submit bind / escape ──► daemon (stop, finalize)
daemon ──► type/paste into still-focused window ──► hide overlay
```

The overlay **never takes keyboard focus** in any of the four Wayland tools:
whisper-overlay [`set_keyboard_mode(KeyboardMode::None)`](https://github.com/oddlama/whisper-overlay/blob/main/src/app.rs),
hyprwhspr [`set_keyboard_mode(KeyboardMode.NONE)`](https://github.com/goodroot/hyprwhspr/blob/main/lib/mic_osd/window.py),
OpenHyprWhisper [`WlrLayershell.keyboardFocus: WlrKeyboardFocus.None`](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/quickshell/overlay.qml).
That is what makes "type into the previously-focused window" trivial: nothing
was ever unfocused. Superwhisper's recording window *does* take focus (it has
clickable stop/cancel/mode controls, [docs](https://superwhisper.com/docs/get-started/interface-rec-window.md)),
which is only possible because macOS CGEvents can be targeted at a remembered
app - no Wayland tool relies on this.

## 2. Overlay windows on Hyprland/wlroots: layer-shell, not window rules

All four Wayland overlays use **zwlr_layer_shell_unstable_v1** surfaces, not
regular windows:

- Protocol: layer surfaces attach to `background|bottom|top|overlay` layers of
  an output with margins/anchors; keyboard interactivity is
  `none|exclusive|on-demand` ([protocol XML](https://wayland.app/protocols/wlr-layer-shell-unstable-v1), linked from [gtk4-layer-shell README](https://github.com/wmww/gtk4-layer-shell#gtk4-layer-shell)).
- **GTK apps can attach layer shell**: [gtk-layer-shell](https://github.com/wmww/gtk-layer-shell) (GTK3,
  "complete and in maintenance mode - new projects are recommended to use
  GTK4") and [gtk4-layer-shell](https://github.com/wmww/gtk4-layer-shell) (GTK4, also handles ext-session-lock).
  Both support C + GObject introspection (Python/Vala/Rust/Ruby). Supported on
  wlroots (Sway/Hyprland), Smithay (COSMIC), KDE; **not GNOME-on-Wayland, not
  X11** ([README](https://github.com/wmww/gtk4-layer-shell#supported-desktops)).
- The canonical recipe, from four independent implementations:

| Setting | whisper-overlay (Rust) | hyprwhspr (Python) | OpenHyprWhisper (QML) | SwayOSD (Rust) |
| --- | --- | --- | --- | --- |
| layer | `Overlay` | `OVERLAY` | `WlrLayer.Overlay` | `Overlay` |
| keyboard | `None` | `NONE` | `None` | (default none) |
| anchor | bottom + margin 200 | bottom + margin 130 | bottom/top + margin | bottom + margin |
| exclusive zone | - | `-1` | `0` | `-1` |
| namespace | app id | `mic-osd` | `openhyprwhisper` | `swayosd` |

  Sources: [whisper-overlay app.rs](https://github.com/oddlama/whisper-overlay/blob/main/src/app.rs) (`init_layer_shell`, `set_layer(Layer::Overlay)`, `set_keyboard_mode(None)`, `set_anchor(Edge::Bottom, true)`, `set_margin(Edge::Bottom, 200)`), [hyprwhspr window.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/mic_osd/window.py) ("Layer shell MUST be initialized immediately after window creation"), [overlay.qml](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/quickshell/overlay.qml) (`exclusiveZone: 0`, namespace for rules), [SwayOSD osd_window.rs](https://github.com/ErikReider/SwayOSD/blob/main/src/server/osd_window.rs). `exclusive_zone -1` per protocol = this surface does not yield to others' space reservations.

- Keyboard-*taking* layer menus choose differently, proving the knob is
  per-app: [wlr-which-key](https://github.com/MaxVerevkin/wlr-which-key/blob/master/src/main.rs) uses `Layer::Overlay` +
  `KeyboardInteractivity::Exclusive` plus optional
  `zwp_keyboard_shortcuts_inhibit_v1` so compositor binds don't fire while the
  menu is open; [wlogout](https://github.com/ArtsyMacaw/wlogout/blob/master/main.c) (GTK3 + gtk-layer-shell,
  namespace `logout_dialog`, all edges anchored, exclusive `-1`) sets
  keyboard interactivity on. wlogout also ships a **`-p layer-shell|xdg`**
  protocol switch, noting layer-shell "allows transparency effects; however,
  only a few compositors correctly support it" while xdg works everywhere
  ([man page](https://github.com/ArtsyMacaw/wlogout/blob/master/man/wlogout.1.scd)) - a useful fallback shape, though for a dictation OSD on Hyprland
  layer-shell is the native fit.

### Hyprland integration specifics

- Layer surfaces are invisible to window rules; Hyprland has separate
  **layer rules matched on namespace** (`hyprctl layers` lists namespaces),
  with effects `blur`, `no_anim`, `no_screen_share`, `order`, `dim_around`
  ([layer rules wiki](https://wiki.hypr.land/configuring/core/rules/layer-rules/); official example: `hl.layer_rule({ match = { namespace = "waybar" }, blur = true })`).
  Pick a stable namespace (`steno`) and any blur/anim tweaks become one rule.
- If an overlay must be a regular window instead (wlogout-style), the relevant
  static rules are `float`, `pin` ("ignored for non-floating windows"),
  `no_initial_focus`, `size`, `center`, and dynamic effects `no_focus`
  ("Disables focus to the window"), `stay_focused`, `focus_on_activate`,
  `no_anim`, `opacity` ([window rules wiki](https://wiki.hypr.land/configuring/core/rules/window-rules/)). No researched dictation tool needs
  this on Wayland - it's the X11-era shape.
- Focus behavior: a layer surface with keyboard `none` **cannot** be focused;
  the compositor keeps giving keys to the regular focused window. That is the
  protocol contract the dictation overlays exploit (layer-shell XML above),
  and it removes the "hand focus back" problem entirely.

## 3. Text delivery on Wayland

Three proven mechanisms, often layered as fallbacks:

1. **Virtual keyboard protocol (wtype pattern)** - [wtype](https://github.com/atx/wtype/blob/master/main.c) is a
   no-daemon client of `zwp_virtual_keyboard_manager_v1`: it builds a keymap
   from the typed characters (`xkb_utf32_to_keysym` → dynamic keymap upload),
   presses/releases keycodes, and "when wtype terminates, all the pressed
   keys/modifiers get released, as the compositor destroys the associated
   virtual keyboard object" ([README](https://github.com/atx/wtype)). No root, no `/dev/uinput` - the compositor
   gates protocol access. Does **not** reach XWayland apps (see below).
   whisper-overlay types via [enigo](https://github.com/oddlama/whisper-overlay/blob/main/src/keyboard.rs) which uses the same
   `virtual-keyboard-v1` protocol ([README](https://github.com/oddlama/whisper-overlay#-whisper-overlay: "Utilizes layer-shell and virtual-keyboard-v1")).
2. **Kernel uinput (ydotool pattern)** - `ydotoold` "holds a persistent
   virtual device, and accepts input from ydotool" ([man](https://github.com/ReimuNotMoe/ydotool/blob/master/manpage/ydotoold.8.scd));
   it "requires access to `/dev/uinput`. **This usually requires root
   permissions**" ([README](https://github.com/ReimuNotMoe/ydotool#important-note)). Clients talk to the daemon over an **AF_UNIX
   SOCK_DGRAM** socket - default `/tmp/.ydotool_socket`, `$XDG_RUNTIME_DIR/.ydotool_socket`
   when set, else `-p`; default perm `0600`; client honors `YDOTOOL_SOCKET`
   ([ydotoold.c](https://github.com/ReimuNotMoe/ydotool/blob/master/Daemon/ydotoold.c), [ydotool.c](https://github.com/ReimuNotMoe/ydotool/blob/master/Client/ydotool.c)). `key` takes **raw evdev
   keycodes** (`28:1 28:0` = Enter, [man](https://github.com/ReimuNotMoe/ydotool/blob/master/manpage/ydotool.1.scd)),
   so chords are physical-key dependent - hyprwhspr documents non-QWERTY and
   remapped-modifier workarounds ([PASTE.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/PASTE.md)).
   hyprwhspr spawns a **private ydotoold lazily with its own socket** rather
   than using the system service ("hyprwhspr owns this daemon on its own
   socket", [text_injector.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/text_injector.py)).
   steno's `uinput/` package is this mechanism done in-process - the daemon
   itself needs the udev permission instead of a root daemon.
3. **Clipboard + paste chord (wl-copy pattern)** - hyprwhspr's primary path:
   copy text with `wl-clipboard`, send a paste keystroke, restore the old
   clipboard. The chord is auto-detected from the focused window (terminals →
   `Ctrl+Shift+V`, GUI apps → `Ctrl+V`), and on Hyprland the keystroke is
   injected **by the compositor itself** via its native shortcut dispatcher
   (`sendshortcut`), with `wtype`, then `ydotool key` as fallbacks; XWayland
   apps get `ydotool` then `xdotool` ([PASTE.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/PASTE.md)). OpenHyprWhisper's clipboard mode does the two-selection dance:
   `wl-copy` + `wl-copy --primary`, then `ydotool key 42:1 110:1 110:0 42:0`
   (**Shift+Insert**, physical keycodes 42=shift, 110=insert), then restores
   both clipboards ([bin/ohw](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/bin/ohw)). Tunables that proved necessary: `clipboard_settle_delay`
   (default **0.15 s** between copy and chord) and clipboard save/restore
   ([PASTE.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/PASTE.md)).

What dictation tools actually ship: clipboard+chord as primary when the
compositor can inject (hyprwhspr on Hyprland), virtual-keyboard typing as
primary when it can't or as the "instant" default (ohw `INJECT=paste` tries
`wtype` then `ydotool type`, [bin/ohw](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/bin/ohw)), uinput for anything the
compositor path can't reach (XWayland, terminals with unusual chords, hyprwhspr's
[NumLock workaround](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/PASTE.md)). Two known wtype-side quirks worth copying defenses for:
COSMIC "keeps the modifiers" when a modifier chord starts with an Insert
release ([hyprwhspr #288](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/PASTE.md)), and a failed paste leaves text recoverable via a
`copy-last`/`paste-last` retention command ([PASTE.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/PASTE.md)).

## 4. Finish gestures and hotkey→session IPC

**Control transports in use, ranked by adoption:**

- **FIFO in `$XDG_RUNTIME_DIR`** - hyprwhspr's `recording_control` FIFO
  accepts `start|stop|release|cancel|submit|model_unload|model_reload` lines,
  explicitly "for immediate push-to-talk response" and for compositor binds:
  `bind = …, exec, echo "start" > "$XDG_RUNTIME_DIR/hyprwhspr/recording_control"`
  ([HOTKEYS.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/HOTKEYS.md), [RecordingControlServer](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/recording_control_server.py) - also replaces legacy regular files with FIFOs at startup).
  The killer property: a compositor bind is a **shell command**, so control
  needs no daemon-side input grab, no `input` group, no client library.
- **Unix socket** - hyprwhspr's `hyprwhspr.sock` for capture clients (single
  subscriber, JSON, [paths.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/paths.py), [RecordingControlServer](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/recording_control_server.py)); ydotoold's socket
  (above); SwayOSD's DBus is the same shape for toolkits with a bus ([client/main.rs](https://github.com/ErikReider/SwayOSD/blob/main/src/client/main.rs)). This is the shape steno's livecontrol socket matches.
- **State files + polling** - hyprwhspr feeds the OSD through runtime-dir
  files: `visualizer_state` (`recording|paused|processing|error|success`),
  `transcript_preview` (written at 50 ms interval), `mic_osd_level_feed` at
  30 Hz ([paths.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/paths.py), [runner.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/mic_osd/runner.py)); OpenHyprWhisper atomically renames a state
  file the overlay watches ([bin/ohw](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/bin/ohw)). Good for one-way status; not for commands.
- **Signals** - hyprwhspr signals its *own Python* OSD with SIGUSR1/SIGUSR2
  ([runner.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/mic_osd/runner.py)) - safe because Python installs handlers in-process, and they
  carry generation counters in pid files "so a stale monitor generation can
  never signal a newer one" ([main.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/main.py)). No tool signals a
  **webview** process; that's the dead end steno hit.
- **TCP localhost** - whisper-overlay client↔server: length-delimited JSON
  over `TcpStream` ([app.rs](https://github.com/oddlama/whisper-overlay/blob/main/src/app.rs)); OpenHyprWhisper's whisper-server speaks HTTP
  `/health` + `/inference` ([README](https://github.com/adilzhanY/OpenHyprWhisper#parakeet-engine)).

**Finish gestures:**

| Gesture | Who | Mechanism |
| --- | --- | --- |
| Second press of the same hotkey (toggle) | hyprwhspr, ohw, superwhisper | bind `exec` → CLI/FIFO, daemon decides start vs stop ([HOTKEYS.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/HOTKEYS.md), [ohw README](https://github.com/adilzhanY/OpenHyprWhisper#usage)) |
| Push-to-talk release | hyprwhspr, ohw, whisper-overlay, superwhisper | Hyprland `bindr` writes `release` on key-up ([HOTKEYS.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/HOTKEYS.md)), whisper-overlay watches evdev press/release (below), superwhisper release-to-stop ([docs](https://superwhisper.com/docs/get-started/essential-settings.md)) |
| Hold-vs-tap auto mode | hyprwhspr (400 ms), superwhisper ("quick tap acts as toggle") | daemon-side timer on press/release events ([RECORDING_MODES.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/RECORDING_MODES.md), [superwhisper settings](https://superwhisper.com/docs/get-started/essential-settings.md)) |
| Separate submit bind (long-form) | hyprwhspr | `bind … exec, echo "submit" > FIFO` ([HOTKEYS.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/HOTKEYS.md)) |
| Send shortcut: stop+paste+Enter, optionally double-tap | superwhisper | app-side chord handling: "Set it to a key or a double tap", "A double tap owns its key" ([settings](https://superwhisper.com/docs/get-started/essential-settings.md)) |
| Cancel: Escape bound only while recording | hyprwhspr | `hyprland_cancel_key` - the bind is added during recording and removed after, "your own bind on that key wins" ([HOTKEYS.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/HOTKEYS.md), [hyprland_cancel_key.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/hyprland_cancel_key.py)) |
| Click cancel in overlay | superwhisper, hyprwhspr (GNOME pill) | needs keyboard/mouse on the overlay - superwhisper's window is focusable, layer-shell overlays that want this would need `on-demand`/`exclusive` keyboard |

**evdev hotkeys, two postures** (both live in one daemon thread/task, no
grab-vs-observe ambiguity after you pick):

- *Observe*: whisper-overlay enumerates `/dev/input`, streams events, requires
  the `input` group, and deliberately does **not** grab - "the hotkey is only
  observed and will still be passed to the application that is focused"; it
  also inotify-watches `/dev/input` for hotplug, and avoids the portal
  GlobalShortcuts API because it doesn't work with layer-shell windows
  ([hotkeys.rs](https://github.com/oddlama/whisper-overlay/blob/main/src/hotkeys.rs), [README limitations](https://github.com/oddlama/whisper-overlay#-limitations), [ashpd #213](https://github.com/bilelmoussaoui/ashpd/issues/213)).
- *Grab*: hyprwhspr attaches and optionally `EVIOCGRAB`s devices
  (`grab_keys`), skips its own uinput device to avoid a feedback loop, watches
  udev for hotplug ([global_shortcuts.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/global_shortcuts.py), [keyboard_monitor.py](https://github.com/goodroot/hyprwhspr/blob/main/lib/src/keyboard_monitor.py), ioctl defined in [linux uapi input.h](https://github.com/torvalds/linux/blob/master/include/uapi/linux/input.h)). But its
  recommended alternative is `external_bindings: true` - "Let your compositor
  own the shortcut instead of evdev keyboard grabbing - sometimes better
  compatibility with keyboard remappers", and "Desktop shortcuts do not need
  the `input` group" ([HOTKEYS.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/HOTKEYS.md)).
- Double-tap detection is done app-side over whatever press stream exists
  (superwhisper docs above; hyprwhspr latches on hold duration in
  [RECORDING_MODES.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/RECORDING_MODES.md)). No tool uses EVIOCGRAB specifically for second-press
  detection - it's for exclusive ownership so the compositor never sees the key.

## 5. Focus tracking and hand-back

- **Snapshot at session start**: `hyprctl -j activewindow` returns the active
  window's properties as JSON ([hyprctl wiki](https://wiki.hypr.land/configuring/core/advanced-configuration/using-hyprctl/)); OpenHyprWhisper additionally reads the focused
  window's geometry at record start to anchor the pill to it
  ([overlay.qml "window" mode](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/quickshell/overlay.qml), [bin/ohw overlay_anchor](https://github.com/adilzhanY/OpenHyprWhisper/blob/main/bin/ohw)).
- **Live focus stream**: Hyprland's `.socket2.sock` emits `activewindow>>CLASS,TITLE`
  and `activewindowv2>>ADDRESS` on every active-window change
  ([IPC wiki](https://wiki.hypr.land/ipc/)) - enough to re-target delivery mid-session. The command socket
  `.socket.sock` is processed **synchronously**: "any unclosed connections
  *will cause Hyprland to freeze* until the five-second timeout" ([IPC wiki](https://wiki.hypr.land/ipc/)) - open, write, close, every time.
- **Hand-back**: dispatch `focuswindow` with a window selector; selectors
  include `address:0x…` ([selectors wiki](https://wiki.hypr.land/configuring/selectors/)); Lua-config Hyprland exposes the same as
  `hl.dsp.window.focus({window})` ([dispatchers wiki](https://wiki.hypr.land/configuring/core/dispatchers/)). steno's phase-1 `paste.FocusWindow` does exactly
  this ([paste_linux.go](../../paste/paste_linux.go)).
- **The proven alternative: never lose focus.** All four Wayland overlays use
  keyboard-`none` layer surfaces, so the destination stays focused throughout
  and hand-back is unnecessary (§1/§2). whisper-overlay simply "types into the
  window that is currently focused" ([README](https://github.com/oddlama/whisper-overlay#-whisper-overlay)).
- **Known pitfalls, from primary docs**: hyprwhspr on Sway refuses to paste
  when focus is unknown, and aborts the rest of a live-typed dictation if
  focus changes mid-stream ([PASTE.md](https://github.com/goodroot/hyprwhspr/blob/main/docs/usage/PASTE.md)); Sway pastes also
  require exactly one seat. Hyprland will focus apps that request it unless
  `focus_on_activate` is disabled ([window rules wiki](https://wiki.hypr.land/configuring/core/rules/window-rules/)) - relevant if the overlay (or WebKit) makes
  activate requests. superwhisper keeps a keystroke-simulation delivery
  fallback for fields that block pasting ([advanced settings](https://superwhisper.com/docs/get-started/settings-advanced.md)).

## Recommended architecture for steno

1. **Resident overlay, layer-shell, keyboard-none.** A single `stenod` daemon
   plus one resident overlay process that shows/hides per session - the shape
   every examined tool converged on (§1). Overlay = small GTK4 app +
   gtk4-layer-shell (or GTK3 + gtk-layer-shell to match webkit2gtk-4.1's
   toolkit), layer `OVERLAY`, keyboard `NONE`, anchor bottom, stable namespace
   `steno` for layerrules (§2). **None of the four OSS overlays uses a
   webview**; the Wails/WebKit panel stays for the full meeting panel, not the
   OSD - this removes the JSC-signal and GTK-threading landmines wholesale.
   Overlay ↔ daemon via the stenod unix socket: JSON state frames down
   (recording/transcript-preview/levels, hyprwhspr-file-pattern over a socket),
   one control message up if the overlay ever has clickable controls.
2. **Finish IPC = the socket, plus a FIFO mirror.** `steno finish` (and
   `start`/`cancel`/`submit`) over `$XDG_RUNTIME_DIR/steno/steno.sock`,
   matches ydotoold/hyprwhspr-socket/SwayOSD-DBus precedent (§4). Also serve a
   `control` FIFO so compositor binds stay plain shell: `echo cancel > …`,
   which is how hyprwhspr keeps binds dependency-free. No POSIX signals to the
   overlay - signals are only proven against self-owned Python daemons (§4).
3. **Hotkeys: compositor-owned binds, not evdev grabs.** `bind` (toggle) +
   `bindr` (push-to-talk release) + a cancel key bound only while recording +
   an optional long-form `submit` bind - all `exec` into the socket/FIFO
   (§4). Keep any evdev observer behind a config gate like hyprwhspr's
   `external_bindings`, default off; it costs the `input` group and remapper
   conflicts. Tap-vs-hold (400 ms) and double-tap are daemon-side timers on
   bind-driven press/release events, exactly superwhisper's semantics (§4).
4. **Delivery: keep the phase-1 pair, order them like hyprwhspr.** Primary
   wl-copy + compositor chord (`sendshortcut`, 0.15 s settle, restore
   clipboard) on Hyprland; uinput typing (existing `uinput/`) as the fallback
   and for XWayland - hyprwhspr's matrix is the reference (§3). Retain
   `copy-last`/`paste-last` recovery; type-by-keystroke mode for blocking
   fields is superwhisper's documented fallback (§3, §5).
5. **Focus: prefer not-taking it.** With a keyboard-none overlay the phase-2
   focus-return hack disappears; still snapshot `hyprctl -j activewindow` at
   session start and subscribe to `activewindowv2` on socket2 to re-target
   delivery if the user switches windows mid-dictation, and abort live typing
   on focus loss like hyprwhspr (§5). Remember socket1 is synchronous - never
   hold it open.

## Not verified against a primary source

- **Wispr Flow internals** (process model, IPC, delivery): closed source; the
  public help center is marketing/UI docs only. Everything above excludes it.
- **Superwhisper implementation details**: claims rest on official docs
  (linked inline), not source - macOS-only mechanisms (CGEvent targeting,
  double-tap "owns its key") are documented behavior, not code.
- **waybar's namespace string**: waybar links gtk-layer-shell ([subprojects/gtk-layer-shell.wrap](https://github.com/Alexays/Waybar/blob/master/subprojects/gtk-layer-shell.wrap)) and the official Hyprland wiki layer-rule
  example matches `namespace = "waybar"` ([layer rules](https://wiki.hypr.land/configuring/core/rules/layer-rules/)); I did not trace the namespace set in waybar source.
- **`hyprctl dispatch focuswindow address:…` keyword form**: steno uses it
  working today ([paste_linux.go](../../paste/paste_linux.go)); current wiki documents the Lua `focus` dispatcher and
  `address:` selectors, but the keyword dispatch table moved in the Hyprland
  source tree and was not re-traced.
- **glibc's SIGRTMIN reservation / WebKit JSC's SIGUSR1 handler** (steno's
  own bug premises, from the task brief): repo-internal knowledge, not
  re-verified here.
