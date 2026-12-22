# Meetings (Phase 2) - local-first capture + auto-school later

Meetings are the core of the **auto-school-recorder v2** role: capture a
lecture or meeting locally, transcribe it with channel-based speaker labels
(`me` = microphone, `other` = system loopback), keep everything on disk,
and submit derived transcript/notes to auto-school when the user configures
an ingest connection.

## Local-first, auto-school later

- **Source of truth is local.** The SQLite session store
  (`<data dir>/steno.db`, per OS) and temporary audio files
  (`<data dir>/meetings/<session-id>/{mic,system}.wav`) are written
  without any network or login. Capture and local ASR must work offline.
- **Auto-school auth is a later seam, not a dependency of capture.** The
  Ingest v2 client will be an optional outbound layer: per-user ingest token
  resolved at call time from `key_env`/OS keyring (same pattern as LLM
  cleanup keys), idempotent requests, resumable `pending-uploads.jsonl`
  queue. Managed auth/provisioning can plug into that seam later without
  changing local storage.
- **Derived-first**: `POST /api/ingest/session` ships transcript, notes and
  timeline; media shipping is optional per session. Failures queue locally
  and replay; all server ops are idempotent upserts.

## Local data model (v1 schema)

`store/` package (pure-Go `modernc.org/sqlite`):

- `sessions`: `id`, `kind` (`meeting` or `dictation`), `title`,
  `started_at`/`ended_at` (Unix ms), `duration_ms`, `status`
  (`recording`/`completed`/`failed`), `mic_device`, `system_device`,
  `audio_mic`, `audio_system`, `notes`, `sync_state` (`''` or `pending`
  for cloud-history fallback).
- `segments`: `id`, `session_id` (FK cascade), `channel` (`me`/`other`),
  `t0_ms`, `t1_ms`, `text`, `raw_text`, `model`, `created_at`.
- `summaries`: `id`, `session_id` (FK cascade), `created_at`,
  `range_start_ms`, `range_end_ms`, `text`. On-demand live summaries for
  a meeting, chronological, deleted with the session.
- Indexes on `(session_id, t0_ms, id)`, `(session_id, created_at, id)` and
  `started_at DESC`.

Dictation history uses the same tables: completed dictations are
`kind = 'dictation'` sessions with one `me` segment, raw and cleaned text,
duration and optional `sync_state`. See [docs/history.md](history.md).

## Capture

`meetings/` starts both channels with the shared `audio` facade and stops
them into mono 16 kHz s16le PCM:

- **Mic (`me`)**: default source, or configured `meetings.microphone_device`.
  Settings > Meetings lists input sources via `pactl -f json list sources`
  (monitor sources filtered out, default marked) with "Default microphone"
  first. The Meetings dashboard page and CLI `meet capture` use it.
- **System loopback (`other`)**: Pulse/PipeWire monitor source. Default is
  the current output sink's `.monitor`, resolved with `pactl get-default-sink`.
  Config can pin a specific monitor source:

  ```json
  "meetings": { "system_audio_device": "alsa_output.usb-...monitor" }
  ```

  Dashboard **Settings > Meetings** lists output devices (via
  `pactl -f json list sinks`, default marked) with a "Default system audio"
  choice. The selector shows output device descriptions and stores the
  monitor source id. Meetings can start mic-muted by default
  (`meetings.mic_muted_by_default`) and the recording controls have a
  per-meeting Mute mic toggle that only silences steno's mic channel
  (zeros keep timeline alignment and VAD skips them).
- **Tool selection / monitor capture**: microphone capture uses
  `pw-record`. For a `.monitor` target, `commandFor` converts
  `<sink>.monitor` -> sink node `<sink>` and adds
  `--properties stream.capture.sink=true` to `pw-record` (PipeWire's native
  sink capture). This streams continuously, silence included, so timestamps
  stay aligned; passing `.monitor` directly to `pw-record --target` falls
  back to the default source, and `parec` on a suspended monitor drops
  silent frames. `parec` remains the fallback only when `pw-record` is
  absent.
- **Streaming to disk (dashboard)**: `meetings.OpenSessionAudio` opens
  `mic.wav` and `system.wav`, and `audio.WAVWriter` appends PCM chunks,
  patching the RIFF/data size fields after every chunk so a crash still
  leaves valid partial WAVs. The session row is created at Start with
  `status = recording` and audio paths, then finalized on Stop. Saved WAVs
  are temporary: after final transcription succeeds (dashboard or CLI),
  `meetings.RemoveSessionAudio` deletes both WAV files and clears the audio
  paths on the session row. Failed transcription keeps the WAVs so Retry
  transcription can decode them.

CLI:

```bash
./bin/steno meet capture -duration 5s -title "Test lecture"
```

Writes both WAVs under `<data dir>/meetings/<session-id>/`, a completed
session row, then runs final-pass ASR unless `-transcribe=false`.

## ASR worker: GPU when available, CPU fallback

Meeting transcription runs in a dedicated `steno-asr-worker` subprocess,
not in the Wails/GTK UI process:

- `asrworker` is a newline-delimited JSON protocol over stdin/stdout
  (PCM is base64 inside JSON). The worker loads the Parakeet model once,
  writes a `{ready, backend}` handshake, then serves sequential requests.
- `cmd/steno-asr-worker` uses `engine/parakeet.NewWithOptions(...,
  useGPU=true)`; `sys/parakeet` and ggml fall back to the CPU backend
  automatically when no GPU/Vulkan device exists. If Vulkan load fails,
  the worker retries explicitly with CPU. If the worker binary is missing
  or fails to start, `engines.BuildMeetings` falls back to the in-process
  CPU engine.
- Config keys: `asr.dictation_device` and `asr.meetings_device` per module
  (`auto`, `gpu`, `cpu`), exposed as Device selectors in Settings >
  Dictation and Settings > Meetings. `auto` uses GPU when available,
  otherwise CPU. `asr.device` remains the fallback when a per-module value
  is empty.
- The GUI process stays free of Vulkan (known GTK `gtk_main` segfault).
  Verified on host and Flatpak: GPU Vulkan device loaded, warm 3s clip
  ~17-42 ms; with Vulkan disabled the worker auto-falls back to CPU and
  still transcribes.
- Flatpak builds ggml with `-DGGML_VULKAN=ON`, adds the `spirv-headers`
  module, installs `/app/bin/steno-asr-worker`, and exposes
  `--device=dri`.
- Resident dictation `steno-live` also uses the worker for `auto`/`gpu`
  and in-process CPU for `cpu` (fallback CPU if the worker is missing).
  The resident builds its engine through `engines.BuildDictationASR` and
  uses native streaming when the model supports it, otherwise falls back to
  `live.Start` rolling preview.

## Final-pass chunked ASR

One engine for everything: **Parakeet** (`asr.dictation` and `asr.meetings`
default `parakeet`). Whisper support stays available in code/config for
later comparison, not the default.

Per channel, `meetings.TranscribeChannel`:

1. Shared `vad/` package (also used by `live/`): 20ms DC-removed frame RMS,
   adaptive threshold `max(0.002, p10(10s) × vad_sensitivity)`, voiced runs padded
   160ms and merged under 500ms gaps, minimum 8 voiced frames, spans
   returned as byte ranges.
2. Low-energy guard: skip a window unless `vad.HasSpeechEnergy` finds at
   least `MinVoicedFrames` (8 x 20ms = 160ms) frames above
   `vad.MinSpeechPeak` (0.020). Ambient noise bursts pass the adaptive floor
   and Parakeet decodes them as "Yeah."/"Thank you."; real speech
   peaks measured 0.05-0.27. This dropped a false `[me] Yeah.` on a silent
   mic during testing and a silent null-sink run produced 0 segments.
3. Split each speech span into overlapping windows: max 10s, 1s overlap.
   Decode with Parakeet; strip normalized opening words that repeat the
   previous window's tail (up to 12 words); assign contiguous timestamps
   covering fresh audio only.
4. Store segments transactionally with `store.ReplaceSegments` (final pass
   replaces any provisional live segments later). Channel label is the
   capture channel; no diarization model.

`meetings.TranscribeSession` reads the saved WAVs, runs the final pass over
both channels and stores the segments. CLI re-run on a saved session:

```bash
./bin/steno meet transcribe -session <id> [-db path]
```

Output prints `[me] ...` and `[other] ...` joined transcript lines.

## Dashboard Meetings page (saved sessions)

Sidebar **Meetings** records, saves and lists local meetings:

- **Start meeting** creates a `sessions` row (`kind = meeting`, title
  editable or auto `Meeting YYYY-MM-DD HH:MM`, `status = recording`,
  resolved mic/system devices) and streams both channels to
  `<data dir>/meetings/<session-id>/{mic,system}.wav` while recording.
- **Live provisional transcript** while recording (incremental): a live
  loop loads the meetings engine once, then every ~2s feeds only newly
  captured PCM into per-channel `meetings.LiveChannel` state. Each tick
  decodes only the uncommitted window (committed byte boundary minus 1s
  overlap), strips words repeated from the previous committed segment,
  commits finished chunks (all but the newest chunk), holds the newest as a
  provisional tail, and commits a single-segment tail once it is identical
  across ticks or followed by ~0.8s silence. It emits `meeting-live` text
  and `segments` updates (channel, t0/t1 ms, text, provisional flag)
  serialized by a transcriber mutex. Live preview text never goes into
  SQLite. `meetings.MergeLiveSegments` merges both channels in elapsed-time
  order.
- **Live timeline**: the live provisional transcript uses the same
  chronological timeline style as the saved meeting, one row per segment
  with channel badge (`Me`/`Other`), elapsed timestamp and text. The newest
  uncommitted tail renders subtly provisional. Update cadence is
  `meetings.live_preview_ms` (blank/0 = auto). Auto defaults to 1000 ms
  when the active worker backend is GPU and 2000 ms on CPU; an explicit
  value in 500-10000 overrides it. Editable in Settings > Danger zone with
  an info tooltip: lower is smoother text and more CPU, higher is less CPU
  (applies to the next meeting).
- **Stop & save** finalizes the WAV headers, marks the session completed,
  reuses committed live chunks (`meetings.LiveChannel.Finalize` decodes only
  the still-uncommitted tail per channel), stores the merged segments via
  `store.ReplaceSegments`, deletes temporary WAVs via `RemoveSessionAudio`
  and returns the stored segments. If live channels are unavailable it
  falls back to the full final pass (`meetings.TranscribeSession`). On ASR
  failure the audio and row stay saved with `status = failed`, and the page
  offers **Retry transcription**. Progress events (`meeting-progress`) move
  through stopping, transcribing and cleanup stages.
- **Saved meetings** lists meetings newest first. Selecting one opens the
  detail card: metadata, chronological transcript timeline with channel
  badges/timestamps, Export Markdown / Export text, retry when failed, and
  delete (removes the row and cascaded segments). Audio players are
  intentionally absent since WAVs are removed after transcription.
- **On-demand summaries** while recording: `Since last` summarizes live
  transcript segments after the coverage end of the latest saved summary
  (the first `Since last` behaves like `From start`); `From start`
  summarizes every live segment from elapsed `00:00`. Each successful
  request stores a `summaries` row with its elapsed range and Markdown
  text, returned with the full chronological list. Errors, cancellation,
  missing LLM setup or Stop while in flight never save a partial summary
  or advance the checkpoint. Summaries run off the capture path, use the
  shared Cleanup LLM profile, and do not modify the transcript. Stop still
  cancels an in-flight summary and runs the normal final cleanup and full
  notes over the final transcript. The recording card shows saved
  summaries as they are created. Completed detail lists saved summaries;
  final notes are highlighted as `Final`, or the last saved summary is
  highlighted when final notes are absent.
- **Export** opens a native save dialog from the saved meeting detail card.
  Default filenames are sanitized meeting titles with `.md` (Markdown) or
  `.txt` (plain text); the chosen path is reported in the detail status.
  On Linux the dialog uses `org.freedesktop.portal.FileChooser` via
  `internal/filedialog`, so the desktop chooses its own picker and the
  Flatpak needs no `--filesystem=home` permission. If the portal service is
  unavailable, the app falls back to the Wails GTK save dialog with
  `CanCreateDirectories` enabled.
  Markdown includes title/metadata, final notes when present, saved on-demand
  summaries in chronological order with ranges, and the timestamped
  channel-labelled transcript (`[MM:SS] Me` / `Other`). Plain text includes
  title/metadata and the transcript with channel labels and timestamps.
  Exports read the current stored cleaned segment text, notes and summaries.
  Completed empty meetings say `No speech detected.`, failed meetings say
  `Transcription failed.` (or `Audio is saved for retry.` when retry audio is
  present), and recording rows say `Meeting is still recording.` Formatting
  lives in `meetings/export.go`; the dashboard payload/dialog lives in
  `panel/dashboard/meeting_export.go`.
- **Clear recording states**: the capture card shows a prominent state
  badge (`Ready`, `Recording` with pulsing dot and timer, `Saving`,
  `Transcribing`, `Cleaning up`, `Saved`, `Failed`), an indeterminate
  progress bar during save/retry, and a sidebar recording dot. Failed saves
  keep Retry visible, and newly saved detail scrolls into view.
- **Crash/shutdown recovery**: closing the app while recording finalizes
  the WAVs and marks the session failed so it can be retried. On startup,
  leftover `recording` meeting rows are marked failed with duration derived
  from the WAV data size. Per-chunk header patching keeps partial audio
  readable.
- Manual backend test verified: recording row + growing WAVs while live,
  live timeline segments from `MeetingPreviewState`, final transcript
  segments in SQLite, WAV cleanup after transcription, list/get, failed
  retry to completed, delete row + audio dir, and stale recording recovery.
  LiveChannel has unit tests for incremental window offsets, committed
  segments, live timeline merge, Finalize tail reuse and stable-tail commit.

## Compact meeting bar

`steno-meetbar` is a compact 620x96 Wails/GTK bar in the same visual
language as the dictation overlay. It is owned by the dashboard and has
no ASR or store logic.

- **Shown on dashboard close**: starting a meeting keeps the dashboard
  open and does not spawn the bar. Closing the dashboard hides it to the
  system tray (StatusNotifierItem, matching Discord's tray behavior) and,
  while a meeting is recording, opens the compact bar. Closing the
  dashboard with no active meeting hides it to the tray so the resident
  dictation bar stays warm. Left-click the tray icon to restore the
  dashboard. The tray context menu has Open steno and Quit steno.
- **Contents**: static state dot, state label, compact timer, meeting
  title, Me/Other meters, muted badge, `Mute mic`/`Unmute mic`,
  `Stop & save`, `Open dashboard` and a close button. Hyprland floats and
  pins the window.
- **IPC**: new `steno/meetbar` package owns `$XDG_RUNTIME_DIR/steno/meetbar.sock`
  (newline JSON). Commands: `status`, `set-mic-muted`, `stop`,
  `show-dashboard`. The dashboard tracker is the single source of truth for
  levels, elapsed time, mute and save phases.
- **Stop flow**: `Stop & save` closes the bar and focuses the dashboard.
  The dashboard owns the subsequent stop, transcription, cleanup and notes
  progress so both windows never duplicate save state. `meeting-saved`
  updates the dashboard page after a bar-triggered stop.
- **Closing the bar**: exits only the bar process. Recording remains in
  the dashboard. Reopening the dashboard from the taskbar keeps its state.
- **Fallback**: plain floating Wails window on Flatpak first. Standalone
  GTK layer-shell overlay comes later.

## Meeting activity detection

`meetingdetect` is a read-only detector modeled on OpenWhisper's microphone
ownership approach. It never captures audio, writes config, or touches the
network.

Detection starts from an active microphone capture stream. An app that is
merely open does not count:

- **Linux probe**: reads Hyprland clients over IPC for window titles and
  classes, and reads PipeWire state from `pw-dump`. Only running
  `Stream/Input/Audio` nodes count. Nodes with `stream.capture.sink` are
  excluded so system-monitor capture is not mistaken for a mic, and steno's
  own processes plus `pw-record` and `parec` helpers are ignored. Stream
  PIDs are not compared against steno's own PID: Flatpak apps live in
  separate PID namespaces where unrelated apps can both be PID 2 (Rusty
  Teams and steno both did). If `pw-dump` is unavailable, the probe falls
  back to `pactl -f json list source-outputs` and skips corked streams.
- **Native apps** require an active microphone stream from a recognized
  call process:
  - Zoom
  - Microsoft Teams (`teams`, `teams-for-linux`, Rusty Teams
    `rusty-teams` / `io.github.danieldaeschle.RustyTeams`, and related
    aliases)
  - Discord
  - Slack
  - Matching window titles such as `Zoom Meeting`, `Microsoft Teams Meeting`
    or `Huddle | ... - Slack` raise confidence from 0.90 to 0.95 and are
    used as the meeting title.
  - Without a voice/call-specific window title, the title defaults to the
    app label (for example `Discord`). A normal Discord text-channel title
    like `#general | server - Discord` is not used as the meeting name.
    Discord's active voice channel name is not scraped or available from
    window metadata.
- **Unknown apps** holding the microphone get a generic resolution instead
  of being ignored:
  - The label comes from a matching visible window class (or the audio
    process name/binary when no window is found), humanized for display
    (for example `some-voice-app` becomes `Some Voice App`).
  - A matching call/voice/meeting window title raises generic confidence
    from 0.70 to 0.80 and becomes the title. Otherwise the title is the
    app label.
  - Browsers without a recognized meeting title stay at confidence 0.45
    and do not become generic apps.
- **Browser pages** require a recognized browser process holding the mic plus
  a matching window title:
  - Google Meet (`Meet - ...`, Meet room code patterns, or `Google Meet`)
  - Teams Web (Teams title plus meeting or call wording)
  - Zoom Web (`Zoom Meeting` or `Zoom Webinar`)
  - Browser suffixes such as ` - Google Chrome` are stripped before matching.
  - Browser mic use without a recognized meeting title returns a low
    confidence 0.45 `browser-call` result, below the 0.60 detection threshold.
- `Result` includes app key, human label, title, confidence and plain-language
  evidence reason.

Platform limits:

- Linux with Hyprland and PipeWire or Pulse state is the only implemented
  probe. Other OS facades return an empty snapshot until ported.
- Browser detection reads the current window or tab title only. It does not
  inspect URLs, DOM state, background tabs or hidden windows.
- Meetings whose tab title does not mention the platform are treated as
  generic browser calls and are not offered.
- Generic unknown-app detection treats any non-browser app holding a
  microphone as a possible call. `meetings.auto_detect` is opt-in for this
  reason; voice recorders or other mic apps can prompt, and Dismiss
  suppresses that app until the call ends.
- `pw-dump` is read per detection pass rather than as a persistent monitor.
- Window-title-only evidence never triggers detection. The microphone signal
  must be present first.

## Offer to record a detected meeting

`meetings.auto_detect` defaults off. Turn it on in Settings > Meetings >
Offer to record meetings. While enabled, the dashboard polls
`meetingdetect.Detect` every 2 seconds and feeds the result into the
`meetingprompt` state machine.

- A prompt appears only after the call is detected steadily for 2 seconds.
  Window titles or an open call app alone never trigger it.
- The prompt is a sticky card at the top of the dashboard with an editable
  title prefilled as `<detected label> YYYY-MM-DD HH:MM` (for example
  `Discord 2026-12-19 16:20` or `Google Meet 2026-12-19 16:20`), matching
  the plain `Meeting YYYY-MM-DD HH:MM` default when no call was detected.
  The card also has `Start meeting` and `Dismiss`.
- `Start meeting` calls the normal `StartMeeting` path: configured
  microphone/system sources, default mute setting, live preview, final
  transcription, optional AI cleanup and notes. It marks that call handled
  so stopping the meeting does not prompt again while the same call is
  still active.
- `Dismiss` suppresses that call's app until detection stays absent for 30
  seconds (call ended). A call in a different app can still prompt. Brief
  detector gaps under 3 seconds do not close a prompt or reset a candidate.
- Nothing prompts while a meeting is recording, stopping, saving or
  transcribing, or while another prompt is already open.
- If the dashboard is hidden to the tray, the prompt is sent as a desktop
  notification (`org.freedesktop.Notifications`) with `Start meeting` and
  `Dismiss` actions. Starting from the notification opens the compact
  meeting bar while the dashboard remains hidden. Restoring the dashboard
  moves the prompt back into the app. Dismissing the notification
  suppresses that call the same way as the in-app button.
- State machine tests live in `meetingprompt/prompt_test.go`.

Platform limits:

- Desktop notifications are implemented on Linux (`notify/notify_linux.go`,
  requires `--talk-name=org.freedesktop.Notifications` in Flatpak). Other
  OS facades return unsupported and keep the in-app prompt.
- There is no pre-roll audio buffer: `Start meeting` begins capture at
  normal `StartMeeting` time.

## Meeting notes and optional LLM cleanup

Settings > Meetings has two opt-in toggles that reuse the LLM profile
configured in Settings > Cleanup (URL, model, keyring key or `key_env`):

- **LLM cleanup** (`meetings.cleanup_enabled`): after final transcription,
  sends numbered transcript lines to the LLM, parses the same numbered line
  shape back into segments, stores cleaned text in `segments.text` and keeps
  the raw Parakeet text in `segments.raw_text`. Uses `cleanup.style`
  (default `professional`, `natural` to preserve wording, or `super_casual`
  for relaxed lowercase conversational text) and forbids em dashes. The
  dictation-only `cleanup.summarize_bullets` option does not apply to meeting
  cleanup or notes. Any prompt or parse failure leaves the raw transcript
  untouched.
- **Generate notes** (`meetings.notes_enabled`): after transcription,
  generates concise meeting notes (summary, key points, action items when
  present) from the final transcript and stores them in `sessions.notes`.
  Empty sections, including `Action items - None`, are omitted by prompt and
  removed after generation by `trimEmptyNoteSections`; the same rule applies
  to live summaries. Notes and cleanup also forbid em dashes.
- Detail view renders notes as styled Markdown (headings, bullets,
  paragraphs, emphasis) with an Edit mode textarea, Save/Cancel and
  Regenerate. Regenerate is explicit opt-in even when automatic notes are
  off. Notes save via `SaveMeetingNotes`; generation via
  `GenerateMeetingNotes`. Settings labels use plain wording: AI cleanup,
  Clean transcript with AI, Write notes with AI, with progress stages
  Cleaning text / Writing notes.
- LLM calls use context timeout (5 minutes), strip thinking blocks and
  never modify the raw fallback on failure. Save result reports a short
  notice such as `cleanup skipped` or `LLM not configured`.
- Store helpers: `SetSessionNotes`; meetings prompts/parsing live in
  `meetings/notes.go` with unit tests, generic chat completion in
  `llm.Complete`.

## Failure-path acceptance checks (2026-12-19)

Tested without touching live config, keyring or network providers:

- **ASR worker failure**: missing worker path falls back to the in-process
  CPU engine (`asrworker/engine_test.go`).
- **Missing model**: `steno asr-check -model <missing>` exits 1 with
  `model file missing`; `RetryMeetingTranscribe` leaves the meeting failed,
  keeps its audio path and keeps the WAV file for retry.
- **LLM failure / timeout**: `llm.Complete` honors the caller context
  deadline; a failing cleanup/notes endpoint leaves the raw transcript
  unchanged, saves no notes and returns `cleanup skipped, notes skipped`.
- **Stale WAV cleanup**: completed meetings with leftover WAVs have the
  files removed and audio paths cleared on startup recovery; successful
  transcription removes session audio; failed sessions keep audio.
- **Restart during recording**: startup recovery changes leftover
  `recording` meetings to `failed`, derives duration from the WAV size and
  leaves the audio available for retry.
- **Meeting trial**: latest completed local meetings have notes saved and
  audio paths cleared; retry transcription and saved detail were confirmed
  live by the user.

Regression tests: `panel/dashboard/meeting_failure_test.go`,
`llm/llm_test.go`, `asrworker/engine_test.go`, `meetings/persist_test.go`.
Prompt tuning was live-confirmed with Professional and Natural cleanup on
the local endpoint (no em dashes inserted, Professional expanded
`gonna` to `going to`, Natural preserved it). Full-day dictation trial is
deferred until normal use provides representative sessions.

## Next in Phase 2

1. **Windows facade later**: WASAPI capture + loopback behind `audio` and
   the `meetings` capture seam.
2. **Cloud history sync** replacing the History cloud stub and draining
   `sync_state='pending'` rows.

The **Ingest v2 client** + resumable queue and auto-school auth seam are
intentionally deferred to the later auto-school integration milestone
(`#5`, `#6`). Local capture, meeting transcription and notes do not depend
on them.
