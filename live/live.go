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
	"errors"
	"strings"
	"sync"
	"time"

	"steno"
	"steno/vad"
)

// Live tuning knobs. Seconds of audio, not samples - humans reason in time.
const (
	liveTick    = 200 * time.Millisecond // preview refresh cadence (was 900ms → 350ms → 200ms)
	liveWindow  = 6                      // seconds re-decoded per tick
	liveOverlap = 1                      // seconds re-included behind the confirmed edge
	liveMinNew  = 0.15                   // seconds of fresh audio before a tick does work
	liveStableN = 2                      // identical consecutive ticks commit the tail

	// VAD constants live in steno/vad; aliases kept for live tests and
	// readability here (absolute floor 0.006, noise-floor multiplier 2.2).
	voiceFrameRMS  = vad.FrameRMSFloor
	voiceFloorMult = vad.DefaultSensitivity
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

	s.mu.Lock()
	all := bytes.Clone(s.pcm)
	fallback := strings.TrimSpace(s.confirmedText)
	confirmedBytes := s.confirmedBytes
	s.mu.Unlock()

	if len(all) == 0 {
		return fallback
	}
	// Reuse the committed live prefix and only decode the uncommitted tail.
	// If the tail decode fails or misses fresh speech, fall back to the full
	// VAD pass so final accuracy never depends on the preview.
	if fallback != "" && confirmedBytes > 0 {
		if out, ok := s.finalizeTail(all, fallback, confirmedBytes); ok {
			return out
		}
	}
	out := FinalText(context.Background(), s.t, all, s.rate, s.mult)
	if out == "" {
		return fallback // preview text is better than nothing
	}
	return out
}

// finalizeTail decodes only the uncommitted audio (with the 1s overlap) and
// appends it to the committed preview text. Ok=false means the caller must
// run the full recording pass.
func (s *Session) finalizeTail(all []byte, confirmed string, confirmedBytes int) (string, bool) {
	if confirmedBytes > len(all) {
		confirmedBytes = len(all)
	}
	if confirmedBytes < 0 {
		confirmedBytes = 0
	}
	if confirmedBytes >= len(all) {
		return confirmed, true
	}
	freshPCM := all[confirmedBytes:]
	freshSpeech := vad.VoicedFrames(freshPCM, s.rate, vad.SpeechThreshold(freshPCM, s.rate, s.mult)) >= 3
	if !freshSpeech {
		return confirmed, true
	}
	bps := s.rate * 2
	start := confirmedBytes - bps // 1s overlap
	if start < 0 {
		start = 0
	}
	if start%2 != 0 {
		start--
	}
	tailPCM := all[start:]
	thresh := vad.SpeechThreshold(tailPCM, s.rate, s.mult)
	pieces := speechSegments(tailPCM, s.rate, thresh)
	if len(pieces) == 0 {
		return "", false
	}
	var b strings.Builder
	decoded := 0
	for _, seg := range pieces {
		if !vad.HasSpeechEnergy(tailPCM[seg.start:seg.end], s.rate) {
			continue
		}
		result, err := s.t.Transcribe(context.Background(), tailPCM[seg.start:seg.end], steno.AudioFormat{
			SampleRate: s.rate,
			Channels:   1,
		})
		if err != nil {
			return "", false
		}
		if len(result.Segments) == 0 {
			continue
		}
		decoded++
		for _, sg := range result.Segments {
			b.WriteString(strings.TrimSpace(sg.Text))
			b.WriteString(" ")
		}
	}
	tail := strings.TrimSpace(b.String())
	if decoded == 0 && freshSpeech {
		return "", false
	}
	if tail == "" {
		return confirmed, true
	}
	tail = strings.TrimSpace(stripOverlapPrefix(tail, confirmed))
	if tail == "" {
		if freshSpeech {
			return "", false
		}
		return confirmed, true
	}
	return strings.TrimSpace(confirmed + " " + tail), true
}

// FinalText runs the full-accuracy VAD-segmented final pass over pcm. It is
// shared by the rolling live session and by failures of a streaming model,
// where the streaming session could not finish its own tail. An empty return
// means no speech was decoded.
func FinalText(ctx context.Context, t steno.Transcriber, pcm []byte, rate int, mult float64) string {
	if t == nil || len(pcm) == 0 {
		return ""
	}
	if rate <= 0 {
		rate = 16000
	}
	if mult <= 0 {
		mult = voiceFloorMult
	}
	// FINAL PASS: VAD-segment the recording - drop the silent gaps so the
	// model has no pauses to hallucinate into (Parakeet emits "Yeah."/
	// "Thank you." inside pauses), then decode each speech piece at full
	// accuracy and join. No voiced audio at all -> nothing was said.
	pieces := speechSegments(pcm, rate, vad.SpeechThreshold(pcm, rate, mult))
	if len(pieces) == 0 {
		return ""
	}
	var b strings.Builder
	for _, seg := range pieces {
		// Same low-energy guard as meeting ASR: a noise blip can pass the
		// adaptive floor and decode as "Yeah."/"Thank you." even though
		// it never reaches MinSpeechPeak. Require 160ms of real speech.
		if !vad.HasSpeechEnergy(pcm[seg.start:seg.end], rate) {
			continue
		}
		if err := ctx.Err(); err != nil {
			break
		}
		result, err := t.Transcribe(ctx, pcm[seg.start:seg.end], steno.AudioFormat{
			SampleRate: rate,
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
	return strings.TrimSpace(b.String())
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
	if total-start > bps*liveWindow {
		start = total - bps*liveWindow
	}
	window := bytes.Clone(s.pcm[start:])
	confirmedBytes := s.confirmedBytes
	hasConfirmed := strings.TrimSpace(s.confirmedText) != ""
	s.mu.Unlock()

	// NO NEW SPEECH ENERGY → no new words. After a sentence is committed,
	// the window is mostly 1s overlap of already-confirmed speech plus the
	// new pause. Re-decoding that overlap with its trailing pad let
	// Parakeet append "Yeah." after the confirmed sentence. Only tick when
	// audio AFTER the confirmed boundary has 160ms of frames above
	// MinSpeechPeak.
	if hasConfirmed && confirmedBytes >= start {
		newAudio := window[confirmedBytes-start:]
		if !vad.HasSpeechEnergy(newAudio, s.rate) {
			return
		}
	}

	// SILENCE GATE: Parakeet hallucinates words on near-silence/noise
	// ("Yeah.", "Thank you." - measured: ambient RMS ≈ 0.002–0.004,
	// speech RMS ≥ ~0.02). Skip ticks whose window has no voiced frames
	// (≥3 frames of 20ms above the speech threshold) - no decode, no ghost
	// text. SpeechThreshold caps the adaptive floor when the window is
	// only speech so the first words preview immediately instead of
	// waiting for a pause to lower p10.
	thresh := vad.SpeechThreshold(window, s.rate, s.mult)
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
		// Drop low-energy noise pieces below the meeting guard's
		// MinSpeechPeak before they can become "Yeah."/"Thank you." and
		// be committed by the stability rule.
		if !vad.HasSpeechEnergy(window[piece.start:piece.end], s.rate) {
			continue
		}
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

// voicedFrames counts 20ms frames whose RMS exceeds thresh.
func voicedFrames(pcm []byte, thresh float64) int {
	return vad.VoicedFrames(pcm, 16000, thresh)
}

// speechSpan is the local byte range shape used by live's loops.
type speechSpan struct{ start, end int }

// speechSegments adapts vad.SpeechSpans to live's local span type.
func speechSegments(pcm []byte, rate int, thresh float64) []speechSpan {
	spans := vad.SpeechSpans(pcm, rate, thresh)
	if len(spans) == 0 {
		return nil
	}
	out := make([]speechSpan, len(spans))
	for i, sp := range spans {
		out[i] = speechSpan{start: sp.Start, end: sp.End}
	}
	return out
}
