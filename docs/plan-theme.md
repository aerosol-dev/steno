# Plan: system default and light mode

Status: scoping done. Phase 1 and Phase 2 are implemented for the dashboard
(`ui.theme`, system resolution, the light token block and the top-right
control). The Linux and Windows dictation bars also read the theme and accept
live changes. The compact meeting bar still needs its pass.

## Goal

Add a `System`, `Dark` and `Light` appearance setting with `System` as the
default, so steno follows the desktop when it can and can be forced either
way. The light palette should feel like auto-school's warm paper theme while
keeping steno's flat, hairline, emerald-accented style.

## What exists today

- The dashboard is dark only. `panel/dashboard/frontend/dist/style.css` has
  a `:root` block with 20 colour tokens plus about 70 hardcoded hex or rgba
  values, mostly hover washes, status tints and shadows.
- The tour card, meeting bar and Windows dictation bar each carry their own
  hardcoded colours.
- The Linux dictation bar sets its colours in `panel/livebar/barui.c`.
- `panel/winbar/frontend/dist/index.html` has its own dark palette.
- There is no appearance setting and no `prefers-color-scheme` handling.

## Reference palette

auto-school's `frontend/src/app/globals.css` uses one emerald accent with a
dark base and a warm light theme. The useful values:

| Role | Dark | Light |
| --- | --- | --- |
| Canvas | `#12131a` | `#faf9f5` |
| Lowest well | `#0d0e15` | `#ffffff` |
| Container low | `#1a1b22` | `#f4f3ee` |
| Container | `#1e1f26` | `#eeede8` |
| Container high | `#292931` | `#e8e7e2` |
| Primary text | `#e3e1ec` | `#16181a` |
| Secondary text | `#bbcabf` | `#4a4d55` |
| Muted text | `#8f909a` | `#63666d` |
| Accent | `#4edea3` | `#085c3e` |
| Hairline | `#3c4a42` | `#d5d9d2` |
| Error | `#ffb4ab` | `#b3261e` |
| Warning | `#ffb36b` | `#9a5b00` |

steno already uses the same emerald `#4edea3` in dark mode. The light accent
becomes the darker emerald `#085c3e` so text and controls keep contrast on
paper.

## Proposed steno palette

Keep steno's current dark look as the baseline and derive light from the
auto-school warm ramp. Do not re-base dark on auto-school's blue-grey
containers unless a side-by-side comparison says it is better.

| Token | Dark, current baseline | Light, proposed |
| --- | --- | --- |
| `--bg` | `#0d0f13` | `#faf9f5` |
| `--side` | `#0a0c0f` | `#f4f3ee` |
| `--panel` | `#14171c` | `#eeede8` |
| `--field` | `#191d23` | `#ffffff` |
| `--field-hover` | `#1d222a` | `#f4f3ee` |
| `--line` | `rgba(255,255,255,0.09)` | `rgba(22,24,26,0.10)` |
| `--line-soft` | `rgba(255,255,255,0.055)` | `rgba(22,24,26,0.06)` |
| `--line-strong` | `rgba(255,255,255,0.17)` | `rgba(22,24,26,0.18)` |
| `--text` | `#e8e9ee` | `#16181a` |
| `--dim` | `rgba(190,199,210,0.68)` | `#4a4d55` |
| `--faint` | `rgba(190,199,210,0.55)` | `#63666d` |
| `--accent` | `#4edea3` | `#085c3e` |
| `--on-accent` | `#06281b` | `#ffffff` |
| `--accent-dim` | `rgba(78,222,163,0.38)` | `rgba(8,92,62,0.38)` |
| `--accent-bg` | `rgba(78,222,163,0.09)` | `rgba(8,92,62,0.09)` |
| `--err` | `#e5484d` | `#b3261e` |
| `--err-bg` | `rgba(229,72,77,0.11)` | `rgba(179,38,30,0.09)` |
| `--warn` | `#e2b45f` | `#9a5b00` |
| `--warn-bg` | `rgba(226,180,95,0.08)` | `rgba(154,91,0,0.08)` |
| `--focus` | `rgba(78,222,163,0.55)` | `rgba(8,92,62,0.45)` |

Additional tokens the hardcoded values need:

- `--hover-wash` and `--active-wash` for ghost buttons, list rows and menu items.
- `--scrim` for the tour card shadow and any modal.
- `--placeholder` for input hints.
- `--track` and `--thumb` for switches and scrollbars.
- `--chip-bg`, `--chip-text`, `--chip-ok`, `--chip-warn`, `--chip-err`.
- `--wave-idle` and `--wave-active` for the dictation bar.
- `--other-accent` for the meeting system channel, currently `#6aa9ff`.

The emerald stays the accent in both modes. auto-school's secondary indigo
and tertiary cyan are not part of steno's identity and should not be added.

## Theme selection

- Add `ui.theme` to config with `system`, `dark` or `light`. Default is
  `system`.
- Config is the shared source because the dashboard, meeting bar, Linux GTK
  bar and Windows bar run as separate processes.
- The dashboard top right gets a compact three-button `Appearance` control
  with system, dark and light icons.
- `System` resolves from the desktop:
  - Dashboard: `matchMedia('(prefers-color-scheme: light)')`, with a live
    listener for OS changes.
  - Windows bars: `HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize\AppsUseLightTheme`.
  - Linux GTK bar: the GTK theme or `gtk-application-prefer-dark-theme` setting, with the freedesktop color-scheme portal as a later refinement.
  - Meeting bar and Windows Wails bar: the same Go resolver as the dashboard.
- Resolve to `data-theme="light"` or `data-theme="dark"` on the document
  root. CSS keeps the dark tokens on `:root` and light overrides on
  `:root[data-theme="light"]`.
- Cache the resolved theme in local storage and apply it from a tiny head
  script before paint, then reconcile with config after `LoadSettings` to
  avoid a flash of the wrong theme.

## Surfaces to cover

1. Dashboard and tour card, WebKitGTK and WebView2.
2. Meeting bar Wails window and its frontend.
3. Linux dictation bar in `barui.c`.
4. Windows dictation bar in `panel/winbar`.
5. Wails `BackgroundColour` for every window. The bar backgrounds are
   opaque, so they must be updated with the theme, not left dark.
6. Tray and notifications. These follow the OS and should not be themed.

The dictation and meeting bars are overlays. Keeping them opaque is still
required. In light mode they become warm paper cards with a darker emerald
accent, not translucent panels.

## Contrast targets

- Body text and labels: WCAG AA, 4.5:1.
- Chips, borders and icons that carry meaning: 3:1.
- Accent button text: 4.5:1 against the accent fill.
- The light accent `#085c3e` on `#faf9f5` and white on `#085c3e` both clear
  4.5:1.
- Check every phase chip, status pill, warning box and channel label in both
  modes.

## Phases

### Phase 1: token foundation

- Replace hardcoded dashboard colours with semantic tokens, no visual change
  in dark.
- Add the light token block behind `[data-theme="light"]`.
- Add a temporary dev switch to flip themes for screenshots.
- Acceptance: dark screenshots are unchanged, light renders every dashboard
  page, no hardcoded colours remain in `style.css`.

### Phase 2: setting and system resolution

- Add `ui.theme`, the top-right appearance control and the system resolver.
- Apply the theme before paint and react to OS changes.
- Acceptance: System follows a live desktop change, Dark and Light override
  it, and the choice survives a restart.

### Phase 3: Wails bars

- Theme the meeting bar and the Windows dictation bar.
- Update opaque window background colours at runtime.
- Acceptance: both bars match the dashboard in all three settings on Linux
  and Windows, without flash or a dark rectangle behind a light card.

### Phase 4: Linux GTK bar

- Port `barui.c` colours to the light palette and read `ui.theme`.
- Keep the existing phase colours in dark and use the darker emerald,
  amber and red in light.
- Acceptance: the bar is readable on a light desktop and still hides at rest.

### Phase 5: audit

- Contrast pass, screenshots at 980, 1280 and 1440, Windows at 100%, 125%
  and 150% scaling, and a check with reduced motion.
- Docs, changelog and the Windows test guide.

## Decisions

- `ui.theme` in `config.json` is accepted.
- Every surface follows the theme: dashboard, tour card, meeting bar, Linux dictation bar and Windows dictation bar.
- `System` is the default and follows the desktop.
- The bars keep their opaque cards, only their colours change.

Still open during implementation:

1. Keep steno's current dark `#0d0f13` canvas or re-base it on auto-school's `#12131a` ramp? Keep steno's dark unless a side-by-side says otherwise.
2. Whether the bars should also follow a live OS theme change or apply it on their next show. The dashboard updates live, the bars can apply on next session for v1.
