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

`store/` package, pure-Go `modernc.org/sqlite`):

- `sessions`: `id`, `kind` (`meeting` or `dictation`), `title`,
  `started_at`/`ended_at` (Unix ms), `duration_ms`, `status`
  (`recording`/`completed`/`failed`), `mic_device`, `system_device`,
  `audio_mic`, `audio_system`, `notes`.
- `segments`: `id`, `session_id` (FK cascade), `channel` (`me`/`other`),
  `t0_ms`, `t1_ms`, `text`, `raw_text`, `model`, `created_at`.
- Indexes on `(session_id, t0_ms, id)` and `started_at DESC`.

Dictation history stays deferred; later dictations can be inserted as
`kind = 'dictation'` sessions using the same channel/segment tables.

## Capture spike (done)

`meetings/` starts both channels with the shared `audio` facade
(`pw-record` / `parec`), resolves the system source from the default sink's
`.monitor` via `pactl` (`audio.DefaultSystemSource`), and stops both into
mono 16 kHz s16le PCM. CLI:

```bash
./bin/steno meet capture -duration 5s -title "Test lecture"
```

It writes two WAVs under the data dir and a completed session row in the
SQLite store, then prints the session id, database path, and byte counts.
Both channels were verified live on Hyprland (default mic + headset monitor
produced ~2s WAVs).

## Next in Phase 2

1. Chunked ASR on both channels: 5-10s windows with 1s overlap feeding
   `segments` rows (`channel`, `t0_ms`, `t1_ms`, text, model), using the
   local whisper/parakeet engines.
2. Dashboard Meetings module: start/stop, live channel-labelled transcript,
   session list/detail from the store, audio playback.
3. Notes/LLM profile for meetings, then Ingest v2 client + resumable queue
   and auto-school auth provisioning seam.
4. Windows facade later: WASAPI capture + loopback behind `audio` and the
   `meetings` capture seam.
