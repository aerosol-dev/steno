// Live dictation: chunked re-decode over the same whisper.cpp context.
//
// Whisper-family models are encoder-decoders - they don't stream token by
// token. The industry pattern (Wispr Flow, OpenWhisper live preview) is what
// this file implements: re-decode a rolling WINDOW of recent audio every
// tick; when the tail text stabilizes (same across 2 ticks) or ends a
// sentence, COMMIT it into the confirmed prefix; emit confirmed + in-flight
// tail as one snapshot string for the UI.
//
// Guarantees:
//   - Stop() re-transcribes the ENTIRE recording once at full accuracy and
//     returns that as the final text. The live preview never degrades the
//     result - worst case it was slightly wrong and got corrected at stop.
//   - Feed() is safe to call from the capture goroutine at any rate.
//
// The stabilization heuristic is intentionally simple. Known limits: a
// sentence genuinely repeated twice in a row can merge; sub-word commits
// can duplicate a word at the overlap edge. Tune after listening to real
// sessions - do not add ML here.
package live

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"steno"
)

// Live tuning knobs. Seconds of audio, not samples - humans reason in time.
const (
	liveTick    = 200 * time.Millisecond // preview refresh cadence (was 900ms → 350ms → 200ms)
	liveWindow  = 6                      // seconds re-decoded per tick
	liveOverlap = 1                      // seconds re-included behind the confirmed edge
	liveMinNew  = 0.15                   // seconds of fresh audio before a tick does work
	liveStableN = 2                      // identical consecutive ticks commit the tail

	// voiceFrameRMS: ABSOLUTE minimum voiced threshold (0.006 ≈ 197 of
	// 32768). Real noise floors vary wildly (measured 50–120 in a quiet
	// room, 300–390 with fans/ambient): a fixed threshold below the floor
	// makes every frame "voiced" → pauses never trimmed → Parakeet
	// hallucinates "Thank you." / "Thanks for watching." / "Продолжение
	// следует..." into them. So the threshold is ADAPTIVE:
	//   threshold = max(voiceFrameRMS, noiseFloor × voiceFloorMult)
	voiceFrameRMS  = 0.006
	voiceFloorMult = 2.2
	// noise floor = p10 of frame RMS over the last voiceFloorSec seconds
	voiceFloorSec = 10
	// voiceFrameBytes: 20ms s16 mono at 16kHz.
	voiceFrameBytes = 640
	// minVoicedFrames: a merged speech segment needs at least this many
	// voiced frames (8 × 20ms = 160ms), else it's a noise blip - a single
	// frame padded to 400ms decoded as "Yeah." in real session audio.
	minVoicedFrames = 8
)

// Callbacks receives live updates. OnUpdate always carries the FULL
// snapshot (confirmed prefix + in-flight tail) - the UI renders one string.
// FloorMult overrides the adaptive VAD threshold multiplier (config
// asr.vad_sensitivity). 0 uses the built-in default (voiceFloorMult).
type Callbacks struct {
	OnUpdate  func(snapshot string)
	FloorMult float64
}

// LiveSession is one in-progress live dictation.
type Session struct {
	t    steno.Transcriber // model MUST be loaded before Start
	rate int
	cbs  Callbacks
	mult float64 // adaptive VAD multiplier (callbacks.FloorMult or default)

	mu             sync.Mutex
	pcm            []byte
	confirmedText  string
	confirmedBytes int // PCM bytes already covered by confirmedText
	lastTail       string
	stable         int
	running        bool
	stopOnce       sync.Once
	stop           chan struct{}
	done           chan struct{}
}

// Start begins the live tick loop over a LOADED transcriber. The caller
// (an engine) is responsible for model lifecycle; the caller (app) feeds
// audio via Feed and finishes with Stop.
func Start(t steno.Transcriber, rate int, cbs Callbacks) (*Session, error) {
	if t == nil {
		return nil, errors.New("live: nil transcriber")
	}
	mult := cbs.FloorMult
	if mult <= 0 {
		mult = voiceFloorMult
	}
	s := &Session{
		t:       t,
		rate:    rate,
		cbs:     cbs,
		mult:    mult,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		running: true,
	}
	go s.loop()
	return s, nil
}

// Feed appends a chunk of captured s16le PCM.
func (s *Session) Feed(pcm []byte) {
	s.mu.Lock()
	s.pcm = append(s.pcm, pcm...)
	s.mu.Unlock()
}

// PCM returns a copy of all audio fed so far - for the final full-accuracy
// decode, which belongs to the caller.
func (s *Session) PCM() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.pcm)
}

// Stop ends the live loop and returns the final, full-accuracy transcript.
// Blocks while the full decode runs (a few seconds for typical dictations
// on a GPU).
func (s *Session) Stop() string {
	s.stopOnce.Do(func() { close(s.stop) })
	<-s.done

	// Final pass: the whole recording, one accurate decode.
	s.mu.Lock()
	all := bytes.Clone(s.pcm)
	fallback := strings.TrimSpace(s.confirmedText)
	s.mu.Unlock()

	if len(all) == 0 {
		return fallback
	}

	// FINAL PASS: VAD-segment the recording - drop the silent gaps so the
	// model has no pauses to hallucinate into (Parakeet emits "Yeah."/
	// "Thank you." inside pauses), then decode each speech piece at full
	// accuracy and join. No voiced audio at all → nothing was said.
	pieces := speechSegments(all, s.rate, voiceThreshold(all, s.rate, s.mult))
	if len(pieces) == 0 {
		return fallback
	}
	var b strings.Builder
	for _, seg := range pieces {
		result, err := s.t.Transcribe(context.Background(), all[seg.start:seg.end], steno.AudioFormat{
			SampleRate: s.rate,
			Channels:   1,
		})
		if err != nil || len(result.Segments) == 0 {
			continue
		}
		for _, sg := range result.Segments {
			b.WriteString(strings.TrimSpace(sg.Text))
			b.WriteString(" ")
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return fallback // preview text is better than nothing
	}
	return out
}

// loop is the live tick goroutine.
func (s *Session) loop() {
	defer close(s.done)
	ticker := time.NewTicker(liveTick)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.tick()
		}
	}
}

// tick re-decodes the recent window and updates confirmed/partial state.
func (s *Session) tick() {
	s.mu.Lock()
	total := len(s.pcm)
	bps := s.rate * 2 // bytes per second (s16 mono)
	if total-s.confirmedBytes < int(float64(bps)*liveMinNew) {
		s.mu.Unlock()
		return // not enough fresh audio yet
	}
	start := s.confirmedBytes - bps*liveOverlap
	if start < 0 {
		start = 0
	}
	window := bytes.Clone(s.pcm[start:])
	s.mu.Unlock()

	// SILENCE GATE: Parakeet hallucinates words on near-silence/noise
	// ("Yeah.", "Thank you." - measured: ambient RMS ≈ 0.002–0.004,
	// speech RMS ≥ ~0.02). Skip ticks whose window has no voiced frames
	// (≥3 frames of 20ms above 0.006 RMS) - no decode, no ghost text.
	thresh := voiceThreshold(window, s.rate, s.mult)
	vf := voicedFrames(window, thresh)
	if vf < 3 {
		return
	}

	// TRIM SILENCE FROM THE WINDOW: decode only its speech pieces
	// (speechSegments: voiced runs, 160ms pad, pauses >500ms split).
	// Without this the window includes the silence AFTER you stop
	// talking and Parakeet hallucinates into it (appends "Yeah."/"Thank
	// you." when you pause). Same VAD segmentation the final decode uses.
	pieces := speechSegments(window, s.rate, thresh)
	if len(pieces) == 0 {
		return
	}
	var parts []string
	lastSpeechEnd := 0 // offset within window where the last decoded speech ends
	for _, piece := range pieces {
		result, err := s.t.Transcribe(context.Background(), window[piece.start:piece.end], steno.AudioFormat{
			SampleRate: s.rate,
			Channels:   1,
		})
		if err != nil {
			continue // decode hiccups are skipped; next tick tries again
		}
		for _, sg := range result.Segments {
			parts = append(parts, strings.TrimSpace(sg.Text))
		}
		lastSpeechEnd = piece.end
	}
	if len(parts) == 0 {
		return
	}
	text := strings.Join(parts, " ")
	text = stripOverlapPrefix(text, s.confirmedText)

	// ONSET BLIP GUARD: a lone short word decoded from <160ms of voiced
	// audio is almost always a hallucination of the speech attack
	// ("Yeah." flashing before the real first words). Wait for the next
	// tick instead of showing it.
	if s.confirmedText == "" && vf < 8 && len(strings.Fields(text)) <= 1 {
		return
	}

	s.mu.Lock()
	if text == s.lastTail {
		s.stable++
	} else {
		s.stable = 0
	}
	s.lastTail = text

	// Commit ONLY when the tail is identical across consecutive ticks.
	// (The previous rule ALSO committed on sentence-final punctuation,
	// but Parakeet punctuates PARTIAL decodes ("The panel.", "must be."),
	// freezing every partial into the confirmed prefix; later re-decodes
	// differed and couldn't strip it → duplicated preview text and a
	// stuck "Yeah." at the start.)
	commit := s.stable >= liveStableN
	snapshot := strings.TrimSpace(s.confirmedText + " " + text)
	if commit {
		s.confirmedText = strings.TrimSpace(s.confirmedText + " " + text)
		// Advance the audio boundary to the END OF THE LAST SPEECH PIECE,
		// not to `total`: committing during a pause used to put the
		// boundary inside silence, so the next window (confirmed-1s
		// overlap) started mid-word in the last sentence - the model
		// decoded that 0.4s fragment as "Yeah." and the overlap strip
		// couldn't match it. Now the next window always starts ~1s
		// before real speech.
		s.confirmedBytes = start + lastSpeechEnd
		s.lastTail = ""
		s.stable = 0
		snapshot = s.confirmedText
	}
	s.mu.Unlock()

	if s.cbs.OnUpdate != nil {
		s.cbs.OnUpdate(snapshot)
	}
}

// stripOverlapPrefix removes the words from the start of tail that duplicate
// the end of confirmed (the overlap region gets re-decoded each tick).
//
// BUGS FIXED (user "double double speaking" report): the old version
// compared tail words RAW against LOWERCASED confirmed words (any capital
// at the overlap edge broke the match), and capped the strip at 4 words,
// a 1-second overlap at normal speech is 3-6 words, so 5+ word overlaps
// were left in place and the preview showed them twice. Now both sides
// are normalized (lowercase, punctuation trimmed) and up to 12 words can
// match.
func stripOverlapPrefix(tail, confirmed string) string {
	cw := strings.Fields(confirmed)
	tw := strings.Fields(tail)
	if len(tw) == 0 || len(cw) == 0 {
		return tail
	}
	for k := min(12, len(tw), len(cw)); k >= 1; k-- {
		match := true
		for i := 0; i < k; i++ {
			if normWord(tw[i]) != normWord(cw[len(cw)-k+i]) {
				match = false
				break
			}
		}
		if match {
			return strings.Join(tw[k:], " ")
		}
	}
	return tail
}

// normWord lowercases and trims surrounding punctuation for comparison.
func normWord(w string) string {
	n := strings.Trim(strings.ToLower(w), ".,!?;:\"'()[]{}…–-")
	if len(n) > 3 && strings.HasSuffix(n, "s") && !strings.HasSuffix(n, "ss") {
		n = strings.TrimSuffix(n, "s")
	}
	return n
}

// voiceThreshold: adaptive voiced threshold = max(voiceFrameRMS,
// p10(frameRMS over last ~10s) x mult). Rejecting a fixed threshold keeps
// silence trimming working on loud-noise microphone setups. mult comes
// from config asr.vad_sensitivity (default voiceFloorMult).
func voiceThreshold(pcm []byte, rate int, mult float64) float64 {
	frameBytes := rate * 2 / 50 // 20ms
	if frameBytes <= 0 {
		return voiceFrameRMS
	}
	n := len(pcm) / frameBytes
	if n == 0 {
		return voiceFrameRMS
	}
	maxFrames := voiceFloorSec * rate / 20
	start := 0
	if n > maxFrames {
		start = n - maxFrames
	}
	vals := make([]float64, 0, n-start)
	for i := start; i < n; i++ {
		vals = append(vals, frameRMS(pcm[i*frameBytes:(i+1)*frameBytes]))
	}
	sort.Float64s(vals)
	floor := vals[len(vals)/10]
	th := floor * mult
	if th < voiceFrameRMS {
		th = voiceFrameRMS
	}
	return th
}

// voicedFrames counts 20ms frames whose RMS exceeds thresh.
func voicedFrames(pcm []byte, thresh float64) int {
	n := 0
	for off := 0; off+voiceFrameBytes <= len(pcm); off += voiceFrameBytes {
		if frameRMS(pcm[off:off+voiceFrameBytes]) > thresh {
			n++
		}
	}
	return n
}

func frameRMS(f []byte) float64 {
	var sum float64
	n := len(f) / 2
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(f[i*2:]))) / 32768
		sum += v * v
	}
	if n == 0 {
		return 0
	}
	return math.Sqrt(sum / float64(n))
}

// speechSegments splits PCM into speech pieces: runs of voiced frames,
// padded 160ms, merging runs closer than 500ms apart; long silences are
// dropped. Returns nil when nothing is voiced.
// speechSpan is a byte range within the source PCM.
type speechSpan struct{ start, end int }

func speechSegments(pcm []byte, rate int, thresh float64) []speechSpan {
	frameBytes := rate * 2 / 50 // 20ms
	if frameBytes <= 0 {
		return nil
	}
	n := len(pcm) / frameBytes
	if n == 0 {
		return nil
	}
	type rng struct{ a, b, voiced int } // frame indices, inclusive
	const pad = 8                       // 160ms worth of frames
	const maxGap = 25                   // merge voiced runs closer than 500ms
	var runs []rng
	for i := 0; i < n; {
		if frameRMS(pcm[i*frameBytes:(i+1)*frameBytes]) <= thresh {
			i++
			continue
		}
		j := i
		for j+1 < n && frameRMS(pcm[(j+1)*frameBytes:(j+2)*frameBytes]) > thresh {
			j++
		}
		nv := j - i + 1
		a, b := i-pad, j+pad
		if a < 0 {
			a = 0
		}
		if b >= n {
			b = n - 1
		}
		if len(runs) > 0 && a-runs[len(runs)-1].b <= maxGap {
			if b > runs[len(runs)-1].b {
				runs[len(runs)-1].b = b
			}
			runs[len(runs)-1].voiced += nv
		} else {
			runs = append(runs, rng{a, b, nv})
		}
		i = j + 1
	}
	var out []speechSpan
	for _, r := range runs {
		if r.voiced < minVoicedFrames {
			continue // noise blip (e.g. breath) - not speech
		}
		out = append(out, speechSpan{r.a * frameBytes, (r.b + 1) * frameBytes})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
