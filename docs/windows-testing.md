# Windows 11 test guide

Status (2026-12-22): Windows 11 x64 beta build. The Windows runner builds
all five executables, the MSI and the portable zip on every push to `main`.
Hardware verification is still pending, so this guide is the manual test
checklist for testers.

## What to download

Attach either file from the GitHub release (or from the `steno-windows`
artifact of the Windows build workflow):

- `steno-<version>-x64.msi` - per-user installer
- `steno-<version>-windows-x64.zip` - portable folder

The builds are unsigned for now. Windows SmartScreen shows a warning on
first launch: choose **More info** then **Run anyway**. Code signing is
tracked in #59.

## Install and launch

1. Run the MSI. It installs under `%LOCALAPPDATA%\Programs\steno` without
   an administrator prompt and creates a Start Menu `steno` shortcut.
2. During setup, optionally enable `Start with Windows` (writes the
   per-user HKCU Run entry).
3. Start `steno` from the Start Menu. The dashboard opens and warms the
   resident dictation bar hidden, loading the selected ASR model.
4. Confirm the tray icon appears. Closing the dashboard hides it to the
   tray. Left-click the tray icon to restore it. The tray menu has
   `Open steno` and `Quit steno`.
5. Start a second copy while the first is open. It should focus the
   existing dashboard instead of opening another window.

Portable build: unzip and run `steno-dashboard.exe` from the unpacked
folder. Keep the DLLs and `steno-*.exe` files together.

## Walkthrough

1. On a fresh profile the walkthrough opens after the dashboard loads. Press
   Next and Back through all six steps and confirm the accent ring lands on
   the resident panel, the AI cleanup card, the meeting card and the History
   layout as each step opens.
2. Close with Escape on step 3 and relaunch. The walkthrough should reopen on
   step 3.
3. Press Skip. Relaunch and confirm it does not auto-open.
4. Click the `?` button in the sidebar footer. It should start again at step
   one. Finish it and confirm it returns to Home.
5. Repeat with keyboard only: Tab and Shift+Tab stay inside the card, Escape
   closes it, and focus returns to the `?` button after a replay.
6. Confirm it does not auto-open while a meeting prompt is visible.
7. Repeat at 125% and 150% display scaling and with reduced motion enabled.

## First-run setup

1. Open **Settings > Dictation**. Pick a model in the catalog. `Auto`
   uses Parakeet Unified English 0.6B for English and Parakeet v3 0.6B
   for other languages. Click Download and confirm the installed state
   and size/language/streaming hints update.
2. Confirm the model file lands under `%LOCALAPPDATA%\steno\models`.
3. Confirm the microphone picker lists WASAPI capture devices and the
   default selection works.
4. Press **Apply** under the hotkey field. It should report the Win32
   backend (`RegisterHotKey`). Settings shows `Win + Shift + D`.
5. Turn the resident dictation bar on in Home. The bar should stay
   hidden at rest once any active session ends.
6. Enable **Offer to record meetings** under Settings > Meetings.

## Dictation

Repeat into Notepad, Windows Terminal and a browser text field.

1. Press `Win + Shift + D`. The bar appears top-center on the active
   monitor. Speak. The phase chip moves `Ready` to `Listening`, the
   waveform stays grey until speech is detected and turns green while
   speaking, and live preview words appear committed normal and
   tentative dim italic.
2. Press `Win + Shift + D` again. The bar shows `Processing` then
   `Saved`, pastes the transcript at the caret, restores the previous
   clipboard and deletes the transcript from the clipboard. The bar hides
   again unless `Keep bar visible when idle` is enabled.
3. In Windows Terminal and other recognized terminals, confirm
   Ctrl+Shift+V is used instead of Ctrl+V.
4. Paste with `Win + V` and confirm clipboard history does not retain
   the transcript.
5. Press Escape while recording. It should cancel like the bar close
   button, discard the transcript and hide the bar.
6. Press the bar close button while recording. It should cancel and hide
   the bar while the resident and hotkey remain active.
7. Speak silence or stop immediately. No empty transcript should paste.
8. Drag the bar by its six-dot grip. It should follow the pointer
   smoothly, clamp to the monitor work area, save the position, and
   restore after restart. Reset position in Settings > Dictation should
   return it to top-center on the active monitor.
9. Enable `Keep bar visible when idle`, confirm the bar stays visible at
   rest, then disable it and confirm it hides again.
10. Hold `Win + Shift + D` down or press it rapidly. It should toggle
    once per press without starting overlapping sessions.

## AI cleanup and dictionary

1. Open **Settings > AI cleanup**. Add a provider, pick a preset, fetch
   models from the endpoint and save a key. Close and reopen the app and
   confirm the key is still stored but never shown.
2. Test the three cleanup styles: Professional, Natural and Super
   casual. Confirm cleanup removes filler words and never inserts em
   dashes.
3. Enable `Summarize as bullets`. The amber warning should be visible.
   Dictate and confirm short `- ` bullets are pasted. Confirm meeting
   cleanup and notes still use normal cleanup.
4. Disable cleanup or use a bad endpoint. The raw transcript should
   still be delivered and History should show the failure fallback.
5. In **Settings > Dictionary**, add a term with misheard variants,
   dictate one of the variants and confirm deterministic replacement in
   the final transcript. Edit and remove terms and confirm persistence.

## History

1. Confirm completed dictations appear in **History** newest first with
   title, date, duration and search.
2. Open a dictation with a changed raw/cleaned pair. Confirm the
   `Cleaned` / `Raw` toggle appears only when the texts differ.
3. Copy and delete a dictation. Confirm two clicks are required to
   delete. Confirm `Copy last` copies the newest transcript.
4. Change **Settings > History > Save dictations** to `Off`, dictate,
   and confirm no new row is stored. Switch back to `On this device`.
   `Cloud` should keep a local pending row until sync is implemented.

## Meetings

1. Open **Settings > Meetings**. Confirm microphone and system audio
   device pickers list WASAPI endpoints, including output devices for
   loopback.
2. Start a short meeting with microphone plus audible system audio
   (music or a call). Confirm both RMS meters move and the live timeline
   updates while recording.
3. Toggle mute mic. The meter should drop while recording continues and
   the timeline stays aligned.
4. Close/hide the dashboard while recording. The compact meeting bar
   should appear and keep capture alive. Stop from the bar. The dashboard
   should restore and save the meeting.
5. Open the saved meeting. Confirm channel-labelled transcript
   (`me`/`other`), notes, summaries, AI cleanup, Markdown and text
   export, retry transcription and delete. Temporary WAVs should be
   removed after successful transcription and kept after a failed retry.
6. Test a meeting with a silent system channel. It should save instead
   of failing transcription.

## ASR and GPU

Windows bundles the CPU and Vulkan engine DLLs. The ASR worker runs on
Vulkan when a usable GPU is present and falls back to CPU automatically.
Choose `auto`, `gpu` or `cpu` per module in Settings > Dictation and
Settings > Meetings (`asr.device` is the fallback). `cpu` forces the
supported CPU path. The worker logs its selected backend and fallback
reason to `%LOCALAPPDATA%\steno\run\live.log`.

## Meeting detection and notifications

1. With `Offer to record meetings` on, join a call in Discord, Slack,
   Zoom, Microsoft Teams or a browser meeting tab (Google Meet, Zoom Web,
   Teams Web) that uses the microphone.
2. Confirm a prompt appears naming the app or meeting title with Start
   meeting and Dismiss. Start meeting should record normally. Dismiss
   should suppress the prompt until the call ends.
3. Confirm there is no prompt while dictation, meeting capture or saving
   is already active, and no prompt when another app holds the microphone
   without a call window.
4. Hide the dashboard to the tray, then start or join a call. A Windows
   notification-area balloon should appear. Clicking it should restore
   the dashboard with the meeting prompt visible. The tray icon should
   also restore the dashboard with the prompt.
5. Leave a call to end detection. The prompt should clear after the call
   releases the microphone.
6. Trigger an error notification (stop immediately with silence, or
   break paste delivery). The bar shows Error and a notification-area
   balloon appears when the bar is from the resident process. Dismissing
   or hiding the bar should leave no stuck notification.

## Tray and lifecycle

1. Close the dashboard while idle. It hides to the tray, the bar stays
   resident and the hotkey still works.
2. Left-click the tray icon. The dashboard restores.
3. Use tray > `Quit steno`. The dashboard, resident bar and worker
   should stop with no orphaned `steno-*.exe` processes in Task Manager.
4. Enable the MSI `Start with Windows` feature, sign out/in and confirm
   the dashboard starts once at login.
5. Upgrade over the previous MSI and confirm config, history, models and
   dictionary terms survive. Uninstall and confirm user data is
   preserved while program files and shortcuts are removed.

## Known limits in the beta

- Notifications use the Windows notification-area balloon. They do not
  have inline action buttons. Clicking a meeting prompt notification
  restores the dashboard, where Start meeting and Dismiss live.
- Meeting detection recognizes apps that hold an active WASAPI capture
  session with a visible call window. Generic apps use a lower-confidence
  prompt, and system audio services are ignored.
- Builds are unsigned (#59), so SmartScreen warns on first launch.
- Live preview may occasionally stall or garble on long phrases on
  Windows. Record the time of the phrase if it happens (#69).
- macOS is not scoped yet (#22).

## Where things live and what to collect for a bug report

- Config: `%APPDATA%\steno\config.json`
- Data, models, SQLite store and bar position: `%LOCALAPPDATA%\steno`
- Runtime socket and diagnostic log: `%LOCALAPPDATA%\steno\run\live.log`
- Screenshots and the steps above that failed. Do not attach API keys.
  Include the Windows version, GPU model and whether `asr.device` was
  `auto`, `gpu` or `cpu`.
