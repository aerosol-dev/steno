# Live dictation preview - internals, tuning, failure modes

How the steno overlay turns microphone audio into the live, word-by-word
preview (and the final transcript), with every constant, the bugs that
shaped it, and how to diagnose it. Code lives in [`live/live.go`](../live/live.go)
(tests: [`live/live_test.go`](../live/live_test.go)); the overlay wiring is in
[`panel/bar/session.go`](../panel/bar/session.go). Architecture context:
[docs/research/overlay-dictation-architecture.md](research/overlay-dictation-architecture.md).

## Data flow

Two preview paths share the bar controller:

**Streaming models** (Parakeet Unified English through transcribe.cpp):

```
pw-record (16 kHz mono s16le)
  → panel capture goroutine (8 KB chunks)
    → stream channel → steno.StreamSession.Feed(chunk)
      → transcribe.cpp buffered stream (7-frame chunk + 7-frame right context)
        → committed + tentative snapshot → panel emits "live" {confirmed, partial}
          → bar renders committed in normal color, tentative dim italic
finish hotkey → StreamSession.Finalize()
  → committed text plus final tail, no full-clip re-decode unless the stream failed
```

**Rolling preview** (Parakeet v3 and other non-streaming models):

```
pw-record (16 kHz mono s16le, raw PCM on stdout)
  → audio.Stream.ReadChunk  (panel feed goroutine, 8 KB chunks, ~25 Hz level events)
    → live.Session.Feed(pcm)            appends to s.pcm under s.mu
      → live.Session.tick() every 200 ms (ticker goroutine)
        → decode → strip overlap → stable-commit → OnUpdate(snapshot) → panel emits "live" text → bar word-diff render
finish hotkey → live.Session.Stop()
  → reuse committed live text and decode only the uncommitted tail (1s overlap)
  → if the tail fails or misses fresh speech: VAD full recording fallback
```

`Stop()` on the rolling path reuses the committed preview text and decodes
only the uncommitted tail. A tail decode error, empty decode over fresh
speech, or missing committed prefix falls back to the full VAD pass, so final
accuracy never depends on the preview. Streaming models finalize their native
stream; a stream error or empty final over speech falls back to the same full
VAD pass.

## Constants (`live/live.go`)

| Constant | Value | Meaning |
| --- | --- | --- |
| `liveTick` | 200 ms | ticker cadence (was 900 → 350 → 200) |
| `liveMinNew` | 0.15 s | fresh audio required since last commit before a tick decodes |
| `liveOverlap` | 1 s | re-decoded audio behind the confirmed edge (context for the next decode) |
| `liveStableN` | 2 | tail must be identical across this many consecutive ticks to commit |
| `liveWindow` | 6 s | cap on the rolling re-decode window; older committed audio is not re-sent |
| `voiceFrameBytes` | 640 | 20 ms s16 mono @ 16 kHz (one VAD frame) |
| `voiceFrameRMS` | 0.002 | absolute minimum voiced threshold (≈ -54 dBFS), after DC removal |
| `voiceFloorMult` | 2.2 | adaptive threshold = noise floor × this |
| `voiceFloorSec` | 10 | window over which the noise floor is estimated |
| `minVoicedFrames` | 8 | merged speech segment must contain ≥8 voiced frames (160 ms) else it's a noise blip |
| `MinSpeechPeak` | 0.020 | 160 ms at/above this fixed RMS counts as speech energy; `SpeechThreshold` caps here when the measured floor is at/below it |

## VAD - adaptive voiced threshold

A 20 ms frame is **voiced** when its DC-removed RMS exceeds a threshold
that is NOT fixed. Frame RMS subtracts the mean sample of each frame so a
constant microphone offset reads as silence instead of raising the noise
floor or energy gate:

```
noiseFloor = p10( DC-removed frame RMS over the last voiceFloorSec (10 s) of audio )
threshold  = max( voiceFrameRMS (0.002), noiseFloor × voiceFloorMult (2.2) )

SpeechThreshold (live preview + final):
if noiseFloor <= MinSpeechPeak (0.020) and threshold > MinSpeechPeak:
    threshold = MinSpeechPeak
```

The cap fixes speech-only windows: when you start talking immediately,
the window has little/no noise, so its p10 is a speech dip. Multiplying
that by 2.2 raised the threshold above every speech frame and the first
preview did not appear until a pause lowered the floor. Capping to
`MinSpeechPeak` lets immediate speech through while still keeping the
measured ambient floor (≤0.016) silent. When the measured floor is truly
above `MinSpeechPeak` (loud environment), the uncapped adaptive threshold
is preserved.

Why adaptive: real mic noise floors vary wildly by setup and moment,
measured **50–120** RMS in a quiet room, **300–390** with fans/ambient. A
fixed 0.006 (197) threshold sat *below* the second case → every frame
counted as voiced → silence trimming never fired → pauses went to the model
→ Parakeet hallucinated into them (see Failure modes).

For the 300–390 floor session, the adaptive threshold came out ≈ 610; real
speech frames were 600–2500.

### `voicedFrames(pcm, thresh) int`
Counts 20 ms frames whose RMS exceeds `thresh` (`frameRMS` helper on
`voiceFrameBytes` chunks).

### `speechSegments(pcm, rate, thresh) []speechSpan`
Splits PCM into speech pieces (returns byte-offset spans `{start, end}`):

1. mark 20 ms frames voiced when `frameRMS > thresh`
2. each voiced run is padded **8 frames (160 ms)** each side and merged
   with the next run when they are **≤ 25 frames (500 ms)** apart
   (`pad = 8`, `maxGap = 25`)
3. merged runs with **< `minVoicedFrames` (8) voiced frames** are dropped,
   a single frame padded to ~400 ms decoded as "Yeah." in real audio

Returns `nil` when nothing is voiced.

## Tick algorithm (`Session.tick`)

1. **Gate - fresh audio**: if `total - confirmedBytes < bps*liveMinNew`
   (0.15 s) → return.
2. **Window**: `window = pcm[max(0, confirmedBytes - bps*liveOverlap):]`
   (1 s of overlap behind the confirmed boundary + all newer audio),
   capped to the last `liveWindow` (6 s) of audio so continuous speech does
   not grow the re-decode cost without bound.
3. **New-audio energy gate**: once a sentence is confirmed, require
   `HasSpeechEnergy(window[confirmedBytes-start:])` (160 ms of frames
   above `MinSpeechPeak`) before decoding. Otherwise the tick would only
   re-decode the 1 s confirmed overlap plus its trailing pad, which made
   Parakeet append "Yeah." after a committed sentence.
4. **Threshold + gate**:
   `thresh := SpeechThreshold(window, rate)` (adaptive, capped above)
   `vf := voicedFrames(window, thresh)` - if `vf < 3` → return (silence gate).
5. **Trim + decode**: `pieces := speechSegments(window, rate, thresh)`.
   Skip each piece without `HasSpeechEnergy(piece)` (same low-energy guard
   as meeting ASR). Decode each remaining piece
   `window[piece.start:piece.end]` with the transcriber and join segment
   texts with spaces. Track `lastSpeechEnd = piece.end` of the last
   decoded piece. If no pieces / no text → return.
6. **Overlap strip**: `text = stripOverlapPrefix(text, confirmedText)`.
7. **Onset blip guard**: if `confirmedText == "" && vf < 8 &&
   len(fields(text)) <= 1` → return (a lone word from <160 ms drained as a
   hallucination of the speech attack, e.g. "Yeah." before real words).
8. **Stabilization / commit** (under lock):
   - `if text == lastTail { stable++ } else { stable = 0 }`, then `lastTail = text`
   - `commit := stable >= liveStableN` (**no sentence-punctuation shortcut!**)
   - snapshot = `confirmedText + " " + text`
   - on commit: `confirmedText += " " + text` and
     **`confirmedBytes = start + lastSpeechEnd`** (end of the last *speech*
     piece - NOT `total`)
9. `OnUpdate(snapshot)` → panel emits the `live` event → UI word-diff render.

### Overlap stripping (`stripOverlapPrefix`)

Compares the tail's first words with confirmed's last words (up to **12**
words, longest match first). Words are normalized by `normWord`: lowercase +
trim surrounding punctuation `.,!?;:"'()[]{}…–-` + tolerate a trailing
plural `s` (`len > 3`, not `ss`) - re-decodes flip "thing" ↔ "things" at the
boundary. Stripped words are returned without the prefix.

## Final transcript (`Session.Stop`)

1. stop ticker, wait for in-flight tick.
2. `all := clone(s.pcm)`, fallback = `confirmedText`.
3. If committed text and a committed byte boundary exist:
   - check fresh audio after the boundary with adaptive VAD; no fresh speech
     returns the committed text without decoding.
   - otherwise decode only the tail from `confirmedBytes - 1s` through the
     end, VAD-segmented, and strip the repeated overlap prefix.
   - any tail decode failure or missing fresh speech falls through to the
     full pass.
4. Full fallback: `FinalText` VAD-segments the whole recording, skips each
   piece without `HasSpeechEnergy` (low-energy guard), decodes the rest at
   full accuracy, and joins texts. Empty → preview fallback.

So silence gaps never reach the model in the final pass either. Streaming
models get the equivalent behavior from transcribe.cpp's `Finalize` plus the
same full-pass fallback on stream failure.

## Capture DC blocking

Windows WASAPI capture enables a per-channel one-pole DC blocker before
downmix and AGC (`pcmConverter.EnableDCBlock`). This keeps a DC-offset
microphone from pinning the AGC envelope high and keeps the VAD energy gate
meaningful. The AGC remains for far-field microphone sensitivity and is still
capped at 40x until Windows testing confirms a lower ceiling is safe.

## Failure modes we hit (and the fixes)

| Symptom | Cause | Fix |
| --- | --- | --- |
| Preview appends **"Yeah." / "Thank you." / "Thanks for watching." / "Продолжение следует…"** at pauses or onset | Parakeet hallucinates on near-silence/noise. Noise-floor session (RMS 300–390) was above the fixed 0.006 threshold → no silence trimming; fixed-gate couldn't help | adaptive threshold (p10×2.2) + `speechSegments` trimming in ticks and final + `minVoicedFrames` blip filter |
| **"Steno" at onset replaced by "Yeah."** flashing | first partial decode of the speech attack | onset blip guard (vf < 8 & 1 word → wait a tick) |
| **Duplicate words in preview** ("The panel. must be. The panel must transcribe. this.") | commit rule included `endsWithSentence(text)`: Parakeet punctuates PARTIAL decodes ("The panel.", "must be.") → every such partial was committed immediately, freezing garbage into the append-only confirmed prefix; later re-decodes differed → strip couldn't match → re-appended | commit ONLY on `stable >= 2`; `endsWithSentence` removed (regression test `TestProgressivePartialsNeverDuplicate`) |
| **"Yeah." appended right after committing a sentence** ("…staying out. Yeah.") | commit set `confirmedBytes = total` - often mid-pause; next window's 1 s overlap started mid-word and decoded the 0.4 s fragment as "Yeah." | commit boundary = `start + lastSpeechEnd` (end of last speech piece) |
| **"Yeah." returns after a sentence even with the boundary fix** | after commit, the tick still re-decoded the 1 s confirmed overlap plus pad while new audio was only pause, so Parakeet appended "Yeah." to the fragment; low-energy noise pieces could also pass adaptive VAD | after commit require `HasSpeechEnergy` in new audio after `confirmedBytes` before decoding; skip per-piece low-energy spans with `HasSpeechEnergy` (same guard as `meetings/transcribe.go`) |
| **First words wait several seconds on immediate speech** | live window had no quiet frames; p10 of speech × 2.2 exceeded every speech frame, so VAD only fired after a pause lowered the floor | `vad.SpeechThreshold` caps threshold at `MinSpeechPeak` when measured floor is ≤ `MinSpeechPeak`; preserves adaptive threshold for genuine loud floor |
| **double double / "thing. The wrong things."** | overlap strip compared RAW tail vs LOWERCASED confirmed (capital at edge broke the match) and capped at 4 words (1 s overlap can be 5–6 words) | normalized comparison (`normWord`), cap 12, plural tolerance |
| **"Thanks for a lot watching" / "staying out"** for "Steno" | Parakeet 0.6b accuracy limit (rare proper nouns, disfluent speech) - not a pipeline bug | future: LLM cleanup profile (DESIGN.md phase 1) with context; hotword support |
| Destination/tile flicker right before paste, plus brief focus jumps | `wl-copy`/`wl-paste` from wl-clipboard 2.3 maps a transient `io.github.bugaevc.wl-clipboard` toplevel on Hyprland for each clipboard operation | the bar uses the in-process GTK clipboard; no wl-clipboard subprocess in the dictation path |

### Measured evidence (2026-12-17)

- 1 s random noise ±50 → Parakeet says `Yeah.` (0.5–1 s ambient room
  slice → `Yeah.` / `Thank you.`), digital zero silence → `no speech
  detected`.
- Real session decode of paused audio (saved via `STENO_SAVE_AUDIO=1`):
  noise floor frames 230–530 RMS (median ~383); speech 600–2500.
  - fixed 0.006 (197) threshold: **0** frames could be called silent.
  - adaptive p10×2.2 → threshold ≈ 500–610 → clean pause detection, per-segment
    re-decode of that recording: 6 speech runs, one noise blip at 15.1–15.5 s
    (1 voiced frame) decoded "Yeah." → dropped by `minVoicedFrames`.
- Replay of that saved session through the fixed pipeline: preview shows
  only progressive refinement ("This is a test." → "This is a test of …
  staying out."), no Yeah/Thank you/Продолжение. Final = full-decode text.

## Diagnostics & knobs

| Knob | Where | Effect |
| --- | --- | --- |
| `STENO_TICK_LOG=0` | bar env | disables `tick +Xms: "<snapshot>"` lines in `live.log` (default ON, `STENO_TICK_LOG` != "0") |
| `STENO_SAVE_AUDIO=1` | bar env | on session finish writes the recording to `$XDG_RUNTIME_DIR/steno/last-<HHMMSS>.wav` (16 kHz mono s16) and logs `saved diagnostic audio: <path> (<n> bytes)` |
| `STENO_GRACE_MS=<int>` | bar env | delivery grace before the paste chord (default 200 ms) |

Focus diagnostics are always logged: `focus before show`, `focus after show`,
`focus after show +50ms`/`+150ms` (fallback restore check), `focus before
paste`, `focus after hide` and `focus after hide +80ms`, with `class` and
`addr`. On the host Hyprland path the standalone GTK bar is a layer-shell
surface with keyboard mode `NONE`, so it never takes focus. The static
`steno-live` Hyprland rule (`float`, `pin`, `no_initial_focus`,
`no_follow_mouse`, `focus_on_activate = false`, `suppress_event`) remains installed by
`steno hotkey --install` for the Flatpak/plain-window fallback, because
Hyprland's Wayland security-context policy hides layer-shell from Flatpak
clients; X11 also uses the plain GTK window fallback. `focus restore -> <addr>`
appears only if a compositor ignored the no-focus hint and the fallback
handback ran. Plain GTK windows (Flatpak, plain Hyprland fallback, X11) use
native compositor move dragging (`gtk_window_begin_move_drag`); Hyprland
`MoveWindow` is never called while visible, geometry is read-only polled and
the settled position is saved in `$XDG_DATA_HOME/steno/bar-position.ini`.
During a native drag the bar sets a temporary `no_focus` property so Hyprland
cannot focus it, and focus handback temporarily sets `cursor:no_warps` around
the focus dispatch so the pointer never moves.
Host layer-shell surfaces cannot use native move, so the six-dot grip uses
global pointer coordinates (Hyprland `cursorpos` or X11 root coords), clamps
to the visible monitor, switches layer-shell monitors across outputs and saves
the top-left position there. On show the bar picks the focused Hyprland
monitor and opens top center 100 px below the top there unless a saved
position belongs to that monitor. On the plain Hyprland fallback Hyprland
focuses the bar on mouse down; focus returns to the remembered destination
window once the position settles. Other Wayland compositors own plain window
placement, so no absolute position is saved or restored.

`live.log` (`$XDG_RUNTIME_DIR/steno/live.log`) lines to know:

```
capture started, target="" (+0s)            - session start latency
live session ready, drained N buffered bytes (+0s)
first live update at +Xms: "..."            - first preview latency
tick +Xms: "..."                            - every subsequent snapshot (STENO_TICK_LOG)
finish signal, recording lasted Xs, N bytes fed
saved diagnostic audio: ...                 - when STENO_SAVE_AUDIO=1
final transcript: N chars: "..."
focus before paste: class="kitty" addr=0x...
delivered ok (chord terminal=false)
```

### Replaying a saved session offline (how the fixes were validated)

Write a tiny main that reads the wav `data` chunk (skip 44-byte header +
any chunks), loads `engine/parakeet` (`parakeet.New(modelPath, "en")` →
`eng.Load` → `eng.StartLive(live.Callbacks{OnUpdate: ...})`), feeds it in
640-byte (20 ms) chunks with a `time.Sleep(20*time.Millisecond)` loop, then
prints `sess.Stop()`. Build/run with `make`'s cgo env (`CGO_CFLAGS`/
`CGO_LDFLAGS` pointing at `third_party/toolchain`). This reproduces the exact
tick-by-tick snapshots a live session would show.

## Tests (`live/live_test.go`)

- `TestFirstWordsAppearQuickly` - fake instant transcriber; first preview
  within 900 ms (currently ~0.2 s) of a 200 ms tick + 0.15 s min-new.
- `TestSilenceGateBlocksHallucinations` - silence must not call Transcribe
  at all.
- `TestSpeechSegmentsSplitsOnLongSilence` - 0.5 s tone + 1 s silence + 0.5 s
  tone → 2 spans; pure silence → nil.
- `TestFinalDecodeDropsSilenceGaps` - fake tx that hallucinates "Yeah." when
  a >0.35 s pause is in the audio; segmented Stop returns "hello hello".
- `TestProgressivePartialsNeverDuplicate` - progressive punctuated partials
  ("The.", "The panel.", …) must never produce a snapshot with repeated
  words (old sentence-commit bug).
- `TestLiveTickTrimsTrailingSilence` - fake tx appends "Yeah." when audio
  ends with >250 ms silence; live snapshots contain no "Yeah.".
- `TestImmediateSteadySpeechStartsPromptly` - low-variance speech-only
  window starts previewing immediately (SpeechThreshold cap).
- `TestLowEnergyNoiseBlipNeverTranscribed` - 0.4 s low-energy blip
  (0.006-0.02 RMS) never reaches transcriber in live or final.
- `TestNoOverlapOnlyDecodeDuringPause` - after confirming "hello", pause
  audio with 1 s overlap never re-decodes or appends "Yeah.".
- `TestStripOverlapPrefixLongAndNormalized`,
  `TestStripOverlapKeepsWhenNoMatch` - overlap edge cases (5- and 12-word
  overlaps, capitalization/punctuation, no match).

## Related

- [DESIGN.md](../DESIGN.md) - phases, cleanup profile (LLM) for accuracy.
- [docs/research/overlay-dictation-architecture.md](research/overlay-dictation-architecture.md)
  how other dictation tools structure the same loop.
- [AGENTS.md](../AGENTS.md) - session handbook, layout, runtime facts.
