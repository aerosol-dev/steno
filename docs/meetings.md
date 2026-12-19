## Dashboard Meetings page (saved sessions)

Sidebar **Meetings** records, saves and lists local meetings:

- **Start meeting** creates a `sessions` row (`kind = meeting`, title
  editable or auto `Meeting YYYY-MM-DD HH:MM`, `status = recording`,
  resolved mic/system devices) and streams both channels to
  `<data dir>/meetings/<session-id>/{mic,system}.wav` while recording.
- **Live provisional transcript** while recording (incremental): a live
  loop loads the meetings engine once, then every ~1s feeds only newly
  captured PCM into per-channel `meetings.LiveChannel` state. Each tick
  decodes only the uncommitted window (committed byte boundary minus 1s
  overlap), strips words repeated from the previous committed segment,
  commits finished chunks (all but the newest chunk), holds the newest as a
  provisional tail, and commits a single-segment tail once it is identical
  across ticks or followed by ~0.8s silence. It emits `meeting-live` text
  updates (committed + tail), serialized by a transcriber mutex. Live
  preview text never goes into SQLite.
- **Stop & save** finalizes the WAV headers, marks the session completed,
  runs the final-pass ASR over the stored WAVs (`meetings.TranscribeSession`
  + `store.ReplaceSegments`) and returns the stored segments. On ASR failure
  the audio and row stay saved with `status = failed`, and the page offers
  **Retry transcription**.
- **Saved meetings** lists meetings newest first. Selecting one opens the
  detail card: metadata, mic/system audio players, chronological transcript
  timeline with channel badges/timestamps, retry when failed, and delete
  (removes the row, cascaded segments, and audio directory).
- **Audio playback** is served by the dashboard's Wails AssetServer
  middleware at `/meeting-audio/<session-id>/{mic,system}.wav`; it only
  resolves files recorded on a known meeting row and supports HTTP range
  requests for seeking.
- **Crash/shutdown recovery**: closing the app while recording finalizes
  the WAVs and marks the session failed so it can be retried. On startup,
  leftover `recording` meeting rows are marked failed with duration derived
  from the WAV data size. Per-chunk header patching keeps partial audio
  readable.
- Manual backend test verified: recording row + growing WAVs while live,
  final transcript segments in SQLite, WAV round-trip, audio middleware,
  list/get, failed retry to completed, delete row + audio dir, and stale
  recording recovery. LiveChannel has unit tests for incremental window
  offsets, committed segments and stable-tail commit.

## Next in Phase 2

1. **Live cleanup**: optional LLM cleanup on committed chunks vs final pass,
   keep stable commit boundaries for long sessions.
2. **Notes/LLM profile** for meetings, then Ingest v2 client + resumable
   queue and auto-school auth provisioning seam.
3. **Windows facade later**: WASAPI capture + loopback behind `audio` and
   the `meetings` capture seam.
4. **Dictation history** later as `kind = dictation` rows in the same store.
