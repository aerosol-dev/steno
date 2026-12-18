# Meetings (Phase 2) - local-first capture + auto-school later

Meetings are the core of the **auto-school-recorder v2** role: capture a
lecture or meeting locally, transcribe it with channel-based speaker labels
(`me` = microphone, `other` = system loopback), keep everything on disk,
and submit derived transcript/notes to auto-school when the user configures
an ingest connection.

## Local-first, auto-school later

- **Source of truth is local.** The SQLite session store
  (`<data dir>/steno.db`, per OS) and audio files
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
  `audio_mic`, `audio_system`, `notes`.
- `segments`: `id`, `session_id` (FK cascade), `channel` (`me`/`other`),
  `t0_ms`, `t1_ms`, `text`, `raw_text`, `model`, `created_at`.
- Indexes on `(session_id, t0_ms, id)` and `started_at DESC`.

Dictation history stays deferred; later dictations can be inserted as
`kind = 'dictation'` sessions using the same channel/segment tables.

## Capture

`meetings/` starts both channels with the shared `audio` facade and stops
them into mono 16 kHz s16le PCM:

- **Mic (`me`)**: default source, or configured `meetings.microphone_device`.
  Settings > Meetings lists input sources via `pactl -f json list sources`
  (monitor sources filtered out, default marked) with "Default microphone
  (follow system)" first. Dashboard preview and CLI `meet capture` use it.
- **System loopback (`other`)**: Pulse/PipeWire monitor source. Default is
  the current output sink's `.monitor`, resolved with `pactl get-default-sink`.
  Config can pin a specific monitor source:

  ```json
  "meetings": { "system_audio_device": "alsa_output.usb-...monitor" }
  ```

  Dashboard **Settings > Meetings** lists output devices (via
  `pactl -f json list sinks`, default marked) with a "Default output (follow
  system)" choice. Language: the selector shows output device descriptions,
  stores the monitor source id.
- **Tool selection / monitor capture**: microphone capture uses
  `pw-record`. For a `.monitor` target, `commandFor` converts
  `<sink>.monitor` -> sink node `<sink>` and adds
  `--properties stream.capture.sink=true` to `pw-record` (PipeWire's native
  sink capture). This streams continuously, silence included, so timestamps
  stay aligned; passing `.monitor` directly to `pw-record --target` falls
  back to the default source, and `parec` on a suspended monitor drops
  silent frames. `parec` remains the fallback only when `pw-record` is
  absent.

CLI:

```bash
./bin/steno meet capture -duration 5s -title "Test lecture"
```

Writes both WAVs under `<data dir>/meetings/<session-id>/`, a completed
session row, then runs final-pass ASR unless `-transcribe=false`.

## Final-pass chunked ASR (done)

One engine for everything: **Parakeet** (`asr.dictation` and `asr.meetings`
default `parakeet`). Whisper support stays available in code/config for
later comparison, not the default.

Per channel, `meetings.TranscribeChannel`:

1. Shared `vad/` package (also used by `live/`): 20ms frame RMS, adaptive
   threshold `max(0.006, p10(10s) × vad_sensitivity)`, voiced runs padded
   160ms and merged under 500ms gaps, minimum 8 voiced frames, spans
   returned as byte ranges.
2. Low-energy guard: skip a window unless `vad.HasSpeechEnergy` finds at
   least `MinVoicedFrames` (8 x 20ms = 160ms) frames above
   `vad.MinSpeechPeak` (0.020). Ambient noise bursts pass the 0.006 adaptive
   floor and Parakeet decodes them as "Yeah."/"Thank you."; real speech
   peaks measured 0.05-0.27. This dropped a false `[me] Yeah.` on a silent
   mic during testing and a silent null-sink run produced 0 segments.
3. Split each speech span into overlapping windows: max 10s, 1s overlap.
   Decode with Parakeet; strip normalized opening words that repeat the
   previous window's tail (up to 12 words); assign contiguous timestamps
   covering fresh audio only.
4. Store segments transactionally with `store.ReplaceSegments` (final pass
   replaces any provisional live segments later). Channel label is the
   capture channel; no diarization model.

CLI re-run on a saved session:

```bash
./bin/steno meet transcribe -session <id> [-db path]
```

Output prints `[me] ...` and `[other] ...` joined transcript lines.

## Dashboard preview (done, not persisted yet)

Sidebar **Meetings** is now an active page (not a Soon placeholder):

- **Start preview** starts dual streaming capture in the dashboard process
  using the configured `meetings.system_audio_device` (default output
  monitor when empty) and emits RMS `meeting-level` events for two channel
  meters: `Me` (mic) and `Other` (system).
- **Live provisional transcript** while recording (incremental): a live
  loop loads the meetings engine once, then every ~1s feeds only newly
  captured PCM into per-channel `meetings.LiveChannel` state. Each tick
  decodes only the uncommitted window (committed byte boundary minus 1s
  overlap), strips words repeated from the previous committed segment,
  commits finished chunks (all but the newest chunk), holds the newest as a
  provisional tail, and commits a single-segment tail once it is identical
  across ticks or followed by ~0.8s silence. It emits `meeting-live` text
  updates (committed + tail), serialized by a transcriber mutex.
- **Stop & transcribe** cancels the live loop, stops both streams, and runs
  the final `meetings.TranscribeChannel` pass over the full in-memory PCM;
  the final preview replaces the live provisional text. It does **not**
  write audio or segments to SQLite yet.
- Shows elapsed timer and the resolved system source name; change the device
  in Settings > Meetings and start a new preview.
- Manual backend test verified live provisional text (`system="Hello
  everyone, this is a test of the meeting trying to"` at ~4s) followed by
  final text (`... transcription system.`), state back to idle. LiveChannel
  has unit tests for incremental window offsets, committed segments and
  stable-tail commit.

## Next in Phase 2

1. **Persist sessions**: save preview WAVs + session row + segments from the
   Meetings page (reuse store), add session list/detail and audio playback;
   final pass replaces provisional text transactionally.
2. **Live cleanup**: optional LLM cleanup on committed chunks vs final pass,
   keep stable commit boundaries for long sessions.
3. **Notes/LLM profile** for meetings, then Ingest v2 client + resumable
   queue and auto-school auth provisioning seam.
4. **Windows facade later**: WASAPI capture + loopback behind `audio` and
   the `meetings` capture seam.
