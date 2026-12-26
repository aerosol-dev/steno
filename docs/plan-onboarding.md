# Plan: first-run walkthrough

Status: implemented in the dashboard (`tour.js`, `onboarding.go`). Manual UI
verification on Linux and Windows is still pending.

## Goal

Show a short guided tour the first time the dashboard opens, and let the user
replay it at any time from Settings.

The tour explains what steno does and where things live. It does not replace
the Home setup checklist, and it does not configure the app for the user.

## Non-goals

- Downloading a model, picking a microphone, applying a hotkey or turning the
  resident bar on from inside the tour. Home already has a readiness
  checklist, and these actions are better done in their own settings panes.
- Touring the dictation bar or meeting bar windows. They are separate
  windows, so the tour covers them by description and the Try it step.
- Screenshots, video or animation assets. The tour is text plus a highlight
  ring so it stays cheap to maintain and works at every window size.
- A "what's new" tour after every release. One stable tour, replayable.
- Localization. The dashboard is English only today.

## Recommended experience

- The tour auto-opens once after the dashboard has loaded Home and Settings,
  on a fresh profile, unless a meeting prompt is already visible.
- It is an eight step card tour, or nine when a model still needs to be downloaded. Each step can navigate to a page or settings
  pane, scroll a target into view and draw an accent ring around it.
- On wide windows the card floats below the target and zigzags left,
  center and right between steps. The page scrolls the target near the top
  when there is not enough room under it. The card sits top center for the
  welcome step and in the middle of the window for the final step. Under 1100 px it becomes
  a bottom sheet, and under 720 px a full width bottom sheet.
- Back, Next and Skip are always available except on the last step. Back
  returns to earlier steps, including steps that changed page or pane.
- Escape or a backdrop click pauses the tour and saves the current step, so
  the next launch resumes there. Skip marks it dismissed and it stops
  auto-opening.
- Finish returns to Home and marks the tour done.
- Replay starts at step one from the `?` button in the sidebar footer,
  without changing the saved done state unless the replay is finished.

## Step outline

| # | id | Target | Purpose | Primary action |
| --- | --- | --- | --- | --- |
| 1 | welcome | none | Say what steno does, that it is local first, and that the tour is short. | Start tour |
| 2 | model | Home resident panel | Only when no model is installed. Recommend Unified English for English or Parakeet v3 otherwise, with a Download button and progress. | Download |
| 3 | dictation | Home resident panel | Explain the hotkey (adapts to hold-to-talk), bar states and paste. Notes the manual shortcut when `canAutoHotkey` is false, plus model and microphone checklist pointers. | Next |
| 4 | cleanup | Home AI cleanup item | Explain optional AI cleanup, text only, keyring storage. | Open AI cleanup |
| 5 | meetings | Meetings nav item | Explain microphone plus computer audio capture, local transcription and the detection prompt. | Open meetings |
| 6 | calendar | Calendar side panel | Explain adding a calendar and the meeting-time reminder. Optional step content adapts to detection support. | Next |
| 7 | history | History nav item | Explain that dictations are saved here, meetings live on the Meetings page, and saving can be turned off. | Open history |
| 8 | try | none | Show the hotkey and a small static preview of the bar. Point at replay from the sidebar `?` and the tray. | Done |

Notes:

- The hotkey is always rendered from `Home().hotkey`, so it reads `SUPER` on
  Linux and `WIN` on Windows.
- Step 2 adapts to `modelReady` and `microphoneReady`. It never claims setup is
  complete when Home reports it is not.
- Step 4 says detection is offered "when available" because a Linux desktop
  outside Hyprland may not report a call.
- The final step shows the hotkey keycaps and a small HTML/CSS mock of the dictation
  bar with a short sample transcript. It does not open the real bar. The user
  can try the hotkey whenever they want.
- Optional topics are still shown in the first version. Every step can be
  skipped by moving forward, and Skip closes the whole tour.

## Entry points and lifecycle

- Auto-open: after startup data loads, when the saved status is `new` or
  `in_progress`.
- Resume: a saved step from `in_progress` opens at that step.
- Skip: sets `skipped`. No auto-open afterwards.
- Finish: sets `done`. No auto-open afterwards.
- Replay: the sidebar footer gets a small `?` button with an accessible
  label. It always starts at step one and leaves the saved state alone until
  finished or skipped.
- If a meeting prompt or an active recording is present at startup, the tour
  does not auto-open. It opens on the next launch or from Replay.

## Persistence

Use a small JSON file in the per-OS data dir, not `config.json`. Tour state is
UI state, not user configuration, and should not show up in a config users
edit by hand.

Path: `<data dir>/onboarding.json`, for example
`~/.local/share/steno/onboarding.json` on Linux and
`%LOCALAPPDATA%\steno\onboarding.json` on Windows.

```json
{
  "version": 1,
  "status": "in_progress",
  "step": 2,
  "updated_at": "2026-12-22T17:00:00Z"
}
```

- `status` is `new`, `in_progress`, `done` or `skipped`.
- `version` is the tour content version. A mismatch with `in_progress`
  restarts at step one. A mismatch with `done` or `skipped` does not re-show
  the tour.
- Missing or malformed files fall back to `new`, and a malformed file is
  logged once.
- Writes are atomic: create a temp file in the same dir, chmod `0600`, write,
  close, rename. Create the dir with `0700`.
- If the data dir is unavailable or read-only, the tour still works for the
  session and logs the save error.

## Platform behavior

The dashboard frontend is shared by Linux and Windows, so the tour is one
implementation.

- Hotkey labels come from the existing `platform.HotkeyDisplay` output.
- Tray copy is generic: closing the dashboard keeps steno running in the tray.
- Meeting detection copy says "when available" and never promises a prompt.
- Data location copy avoids hardcoded paths. Use `SettingsView.configPath`
  where a path is useful, and say "the app data folder" otherwise. Flatpak and
  MSI installs differ.
- No platform-specific CSS. The WebKitGTK and WebView2 targets both get plain
  classes and feature checks, no `:has()` or experimental selectors.
- No new runtime dependency on either platform.

## UI and accessibility

Markup lives in `index.html` as one overlay:

```html
<div id="tourOverlay" class="tour-overlay hidden" role="dialog"
     aria-modal="true" aria-labelledby="tourTitle" aria-describedby="tourBody">
  <div class="tour-card" tabindex="-1">
    <div class="tour-meta">
      <span id="tourProgress" class="tour-progress"></span>
      <button id="tourSkip" class="ghost small" type="button">Skip</button>
    </div>
    <h2 id="tourTitle"></h2>
    <div id="tourBody" class="tour-body"></div>
    <div class="tour-actions">
      <button id="tourBack" class="ghost" type="button">Back</button>
      <span class="spacer"></span>
      <button id="tourNext" class="primary" type="button">Next</button>
    </div>
  </div>
</div>
```

Behavior:

- Focus moves to the card when a step opens. Tab and Shift+Tab are trapped
  inside the card. Closing restores focus to the element that opened the tour.
- Escape pauses. The card never closes silently without saving the step.
- Progress is plain text, for example `2 / 6`, not a row of dots.
- The target gets a `tour-target` class with a 1.5 px accent outline, 4 px
  offset and a scroll margin. Remove it on every step change and close.
- `scrollIntoView` uses `behavior: "smooth"` only when reduced motion is not
  requested.
- Step changes are announced politely. The dialog itself is the live region
  boundary, not every paragraph.
- No pulsing, glowing or gradient highlight. One static ring.
- The card carries small accent pieces: a full-bleed progress line, a mono
  kicker, accent bullet markers and inline keycaps for the hotkey. The kicker
  names a category and never repeats the title.
- Motion is short and directional. The card drops in on open, glides
  between positions on each step, slides right when moving forward and left
  when moving back, the progress line fills, the ring settles from 8 px to
  4 px offset and the mini bar waveform drifts. All of it is disabled under
  reduced motion.
- Copy follows the house style: no em dashes, no semicolons in prose, short
  sentences, no marketing voice.

Visual mode decision: card plus target ring, no dimming backdrop and no
spotlight cutout. The ring is the only highlight.

## Technical design

### Go

New `panel/dashboard/onboarding.go`:

```go
type OnboardingView struct {
    Show   bool   `json:"show"`
    Status string `json:"status"`
    Step   int    `json:"step"`
}

func (a *App) SaveOnboarding(action string, step int) string
```

- `HomeView` gains `Onboarding OnboardingView`.
- `SaveOnboarding` accepts `progress`, `finish` or `skip`.
  - `progress` only writes when the saved status is `new` or `in_progress`,
    so a replay that is abandoned does not start auto-opening.
  - `finish` writes `done`, `skip` writes `skipped`.
  - Step is clamped to `0..20` and ignored for `finish` and `skip`.
- Returns an empty string on success, or the error text, matching the other
  dashboard save bindings.
- A `tourVersion` constant lives next to the step count documentation.

Tests in `panel/dashboard/onboarding_test.go`:

- Missing file returns `new`.
- Malformed JSON returns `new` and does not panic.
- Round trip of each status.
- `progress` is ignored after `done` or `skipped`.
- Version mismatch restarts an `in_progress` tour but keeps `done`.
- Step clamping and atomic write behavior.

### Frontend

- New `panel/dashboard/frontend/dist/tour.js` loaded before `main.js`.
  It exposes `window.Tour` with `init(deps)` and `start(options)`.
  Dependencies are passed in, so it does not depend on globals from
  `main.js`.
- `TOUR_STEPS` is one array of objects:
  `{ id, title, body(ctx), when(ctx), page, pane, target, primary }`.
  `ctx` has `home`, `settings`, `hotkey` and helper functions.
- `main.js` initializes the tour after `LoadSettings` and `refreshHome`,
  then auto-starts when `home.onboarding.show` is true and the meeting prompt
  is hidden.
- The sidebar footer `?` button calls `Tour.start({ replay: true })`.
- `style.css` adds the overlay, card, action row, target ring and the mini bar
  preview using the existing tokens and radii. No new font or image assets.
- `index.html` adds the overlay markup and the footer `?` button.

### Tests

- Go tests for persistence and state transitions.
- Extend `panel/dashboard/ui_overhaul_test.go` with static contracts:
  - The overlay has the dialog role, `aria-modal`, `aria-labelledby`.
  - `tour.js` contains the focus trap, Escape handling, `tour-target`
    cleanup and the reduced motion check.
  - Every `target` selector used by the tour exists in `index.html`.
  - No em dash in the tour copy.
- Manual matrix:
  - Fresh Linux Flatpak profile.
  - Fresh Windows MSI profile.
  - Replay after Done, and after Skip.
  - Escape on step 3, relaunch, resume on step 3.
  - Keyboard only, 980 / 1280 / 1440 widths, Windows 125% and 150% scaling.
  - Reduced motion.
  - Meeting prompt visible at startup.
  - Press the hotkey while the tour is open.
  - Corrupt `onboarding.json` and read-only data dir.

## Phases and acceptance

### Phase 1: state and shell

- Onboarding state file, `HomeView.Onboarding`, `SaveOnboarding`.
- Overlay markup, CSS, focus trap, open and close, progress text.
- Auto-open after startup, pause and resume, Skip and Finish.
- Replay button in the sidebar footer.
- Acceptance: a fresh profile shows the tour once, Skip and Finish stop it
  from auto-opening, Escape resumes on the next launch, Replay works, and a
  corrupt state file starts cleanly.

### Phase 2: steps and context

- All steps, page and pane navigation, target ring, adaptive copy for
  model and microphone readiness.
- The final step shows the hotkey and the mini bar preview.
- Platform-aware hotkey and meeting copy.
- Acceptance: every target is highlighted on the right page at all three
  widths, the hotkey reads correctly on Linux and Windows, the mini bar
  preview renders, and Finish returns to Home.

### Phase 3: polish

- Meeting prompt conflict handling, reduced motion, high DPI, static
  contracts and the manual matrix.
- Docs: `AGENTS.md` docs index and dashboard section, `CHANGELOG.md`,
  `docs/windows-testing.md` tour checks.
- Acceptance: keyboard-only completion, no leftover highlight or focus, no
  auto-open while a meeting prompt or recording is active, no em dashes.

### Later, only if wanted

- Interactive setup steps that can download a model, choose a microphone or
  turn on the resident bar, with progress checks.
- A short "what's new" tour after a release.

## Decisions

Settled:

- Back and Next both work, so the user can move through the tour in either
  direction.
- One tour covers all topics. Optional topics can be skipped by moving on.
- Replay lives behind a `?` button in the sidebar footer.
- The Try it step shows the hotkey and a small static bar preview. It does
  not open the real dictation bar.
- The tour uses a card plus an accent ring around the target. No dimming
  backdrop and no spotlight cutout.
- Escape saves the step and the next launch resumes there. Back and Next stay
  available at every step.

No open decisions remain.
