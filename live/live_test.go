package live

import (
	"context"
	"encoding/binary"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"steno"
)

// instantTx is a fake transcriber that answers immediately, so the test
// measures the SCHEDULE (tick + min-new-audio gating), not inference.
type instantTx struct{}

func (instantTx) Transcribe(_ context.Context, pcm []byte, _ steno.AudioFormat) (steno.Transcript, error) {
	return steno.Transcript{
		Text:     "hello",
		Segments: []steno.Segment{{Text: "hello"}},
	}, nil
}

// TestFirstWordsAppearQuickly pins the low-latency live schedule: the
// first preview must land well under a second (liveTick 350ms, minNew
// 0.3s - previously liveTick 900ms + minNew 2s → ~3s before first words).
func TestFirstWordsAppearQuickly(t *testing.T) {
	updates := make(chan string, 16)
	start := time.Now()
	sess, err := Start(instantTx{}, 16000, Callbacks{OnUpdate: func(s string) {
		select {
		case updates <- s:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Stop()

	// feed speech-like audio in real time: 20ms chunks every 20ms (like capture).
	go func() { feedTone(sess, tonePCM(1.0), 640) }()

	select {
	case <-updates:
		if d := time.Since(start); d > 900*time.Millisecond {
			t.Fatalf("first live update took %v, want < 900ms", d)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("no live update within 1.5s")
	}
}

func TestStripOverlapPrefixLongAndNormalized(t *testing.T) {
	cases := []struct {
		name, tail, confirmed, want string
	}{
		{"basic 2 words", "out quickly", ".......", "out quickly"},
		{"overlap 5 words", "let's test this out. and more", "Alright, let's test this out.",
			"and more"},
		{"capital at edge", "Hello world", "well hello world", ""},
		{"punctuation at edge", "world, next", "hello world", "next"},
		{"no overlap", "brand new words", "completely unrelated stuff", "brand new words"},
		{"overlap 12 words", "a b c d e f g h i j k l tail", "x y a b c d e f g h i j k l", "tail"},
	}
	for _, tc := range cases {
		// weird first case: check just no-panic shape (confirmed junk)
		got := stripOverlapPrefix(tc.tail, tc.confirmed)
		if tc.name == "basic 2 words" {
			if got != tc.want {
				t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
			}
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestStripOverlapKeepsWhenNoMatch(t *testing.T) {
	got := stripOverlapPrefix("the quick brown fox", "hello world")
	if got != "the quick brown fox" {
		t.Fatalf("got %q", got)
	}
}

// countingTx always returns text (like a hallucination) and counts calls.
type countingTx struct{ calls atomic.Int32 }

func (c *countingTx) Transcribe(context.Context, []byte, steno.AudioFormat) (steno.Transcript, error) {
	c.calls.Add(1)
	return steno.Transcript{Text: "Thank you.", Segments: []steno.Segment{{Text: "Thank you."}}}, nil
}

// TestSilenceGateBlocksHallucinations: feeding silence must not call the
// transcriber at all (Parakeet hallucinated "Yeah."/"Thank you." on noise).
func TestSilenceGateBlocksHallucinations(t *testing.T) {
	var tx countingTx
	updates := make(chan string, 8)
	sess, err := Start(&tx, 16000, Callbacks{OnUpdate: func(s string) { updates <- s }})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		quiet := make([]byte, 640) // 20ms of digital silence
		for i := 0; i < 90; i++ {  // 1.8s
			sess.Feed(quiet)
			time.Sleep(20 * time.Millisecond)
		}
	}()
	select {
	case u := <-updates:
		t.Fatalf("update %q on silence - hallucination gate failed", u)
	case <-time.After(1200 * time.Millisecond):
	}
	if n := tx.calls.Load(); n != 0 {
		t.Fatalf("transcriber called %d times on silence", n)
	}
	sess.Stop()
}

// tonePCM: speech-like synthetic audio - 220Hz carrier with a 2.5Hz
// syllable-ish amplitude envelope (0.4..1.0). Variance matters: the
// adaptive VAD threshold is p10(frameRMS)×2.2, so a CONSTANT-amplitude
// tone would sit above its own noise floor and be gated out.
func tonePCM(sec float64) []byte {
	n := int(16000 * sec)
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		t := float64(i) / 16000
		env := math.Abs(math.Sin(2 * math.Pi * 2.5 * t)) // 0..1, zero dips
		v := int16(4000 * env * math.Sin(2*math.Pi*220*t))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
	}
	return buf
}

// feedTone feeds a generated speech-like buffer in real-time 20ms chunks.
func feedTone(sess *Session, buf []byte, chunkBytes int) {
	for off := 0; off+chunkBytes <= len(buf); off += chunkBytes {
		sess.Feed(buf[off : off+chunkBytes])
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSpeechSegmentsSplitsOnLongSilence(t *testing.T) {
	pcm := append(append(tonePCM(0.5), make([]byte, 32000)...), tonePCM(0.5)...)
	segs := speechSegments(pcm, 16000, voiceFrameRMS)
	if len(segs) != 2 {
		t.Fatalf("got %d segments, want 2", len(segs))
	}
	// each piece ~0.5s + 0.16s padding
	for i, s := range segs {
		if l := s.end - s.start; l < 15000 || l > 22000 {
			t.Errorf("seg %d len %d, want ~0.5s + padding", i, l)
		}
	}
	if n := speechSegments(make([]byte, 32000), 16000, voiceFrameRMS); n != nil {
		t.Fatalf("silence returned %d segments, want nil", len(n))
	}
}

// pauseHallucTx hallucinates "Yeah." whenever the window still contains a
// long silent gap (>0.35s) - mimicking Parakeet's pause hallucination.
type pauseHallucTx struct{}

func (pauseHallucTx) Transcribe(_ context.Context, pcm []byte, _ steno.AudioFormat) (steno.Transcript, error) {
	run, max := 0, 0
	for i := 0; i+1 < len(pcm); i += 2 {
		v := int16(binary.LittleEndian.Uint16(pcm[i:]))
		if v > -300 && v < 300 {
			run += 2
			if run > max {
				max = run
			}
		} else {
			run = 0
		}
	}
	text := "hello"
	if max > 11200 { // >0.35s pause left in the audio
		text = "Yeah."
	}
	return steno.Transcript{Text: text, Segments: []steno.Segment{{Text: text}}}, nil
}

func TestFinalDecodeDropsSilenceGaps(t *testing.T) {
	sess, err := Start(pauseHallucTx{}, 16000, Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	sess.Feed(tonePCM(0.5))
	sess.Feed(make([]byte, 32000)) // 1s pause
	sess.Feed(tonePCM(0.5))
	got := sess.Stop()
	if got != "hello hello" {
		t.Fatalf("final = %q, want %q (silence gaps must be cut before decode)", got, "hello hello")
	}
}

// progressiveTx mimics the real model on growing partial windows: each
// call returns a progressively longer prefix of the utterance, punctuated
// as sentence fragments ("The.", "The panel.", …) - the exact pattern
// that used to trigger commit-on-sentence and freeze duplicated garbage
// into the confirmed prefix.
type progressiveTx struct {
	mu    sync.Mutex
	calls int
}

func (p *progressiveTx) Transcribe(context.Context, []byte, steno.AudioFormat) (steno.Transcript, error) {
	p.mu.Lock()
	p.calls++
	k := p.calls
	p.mu.Unlock()
	words := []string{"The", "panel", "must", "transcribe", "this", "sentence"}
	if k > len(words) {
		k = len(words)
	}
	text := strings.Join(words[:k], " ") + "."
	return steno.Transcript{Text: text, Segments: []steno.Segment{{Text: text}}}, nil
}

// TestProgressivePartialsNeverDuplicate: snapshots must never contain a
// word twice (the old sentence-commit turned "The panel.", "must be." …
// into "The panel. must be. The panel must transcribe…").
// TestProgressivePartialsNeverDuplicate: snapshots must never contain a
// word twice (the old sentence-commit turned "The panel.", "must be." …
// into "The panel. must be. The panel must transcribe…").
func TestProgressivePartialsNeverDuplicate(t *testing.T) {
	var mu sync.Mutex
	var snaps []string
	sess, err := Start(&progressiveTx{}, 16000, Callbacks{OnUpdate: func(s string) {
		mu.Lock()
		snaps = append(snaps, s)
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { feedTone(sess, tonePCM(2.4), 640) }()
	time.Sleep(2600 * time.Millisecond)
	mu.Lock()
	got := append([]string(nil), snaps...)
	mu.Unlock()
	if len(got) == 0 {
		t.Fatal("no updates emitted")
	}
	for i, s := range got {
		low := strings.ToLower(s)
		if strings.Count(low, "panel") > 1 || strings.Count(low, "must") > 1 || strings.Count(low, "the") > 1 {
			t.Fatalf("duplicated words in snapshot %d: %q", i, s)
		}
	}
	if last := got[len(got)-1]; !strings.HasPrefix(last, "The panel must transcribe this sentence") {
		t.Fatalf("final snapshot = %q", last)
	}
	sess.Stop()
}

// trailingHallucTx mimics Parakeet's pause hallucination: if the audio it
// receives ends with >250ms of silence, it tacks "Yeah." onto the text.
type trailingHallucTx struct{}

func (trailingHallucTx) Transcribe(_ context.Context, pcm []byte, _ steno.AudioFormat) (steno.Transcript, error) {
	text := "hello"
	tail := len(pcm) - 8000 // last 250ms at 16kHz s16
	if tail > 0 && voicedFrames(pcm[tail:], voiceFrameRMS) == 0 {
		text = "hello Yeah."
	}
	return steno.Transcript{Text: text, Segments: []steno.Segment{{Text: text}}}, nil
}

// TestLiveTickTrimsTrailingSilence: after you stop talking, the live
// window used to include the silence → Parakeet appended "Yeah.".
// speechSegments now trims it (160ms pad only), so no "Yeah." appears.
func TestLiveTickTrimsTrailingSilence(t *testing.T) {
	var mu sync.Mutex
	var snaps []string
	sess, err := Start(trailingHallucTx{}, 16000, Callbacks{OnUpdate: func(s string) {
		mu.Lock()
		snaps = append(snaps, s)
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		feedTone(sess, tonePCM(0.5), 640)
		sil := make([]byte, 640)
		for i := 0; i < 60; i++ { // 1.2s silence after stopping
			sess.Feed(sil)
			time.Sleep(20 * time.Millisecond)
		}
	}()
	time.Sleep(1800 * time.Millisecond)
	mu.Lock()
	got := append([]string(nil), snaps...)
	mu.Unlock()
	if len(got) == 0 {
		t.Fatal("no updates emitted")
	}
	for i, s := range got {
		if strings.Contains(s, "Yeah") {
			t.Fatalf("snapshot %d has trailing hallucination: %q", i, s)
		}
	}
	sess.Stop()
}

// lowVarianceSpeech is speech-level audio with only ~15% level variation,
// so a speech-only window's p10 is near its peak. Standard adaptive VAD
// (p10 * 2.2) puts the threshold above every frame until a pause arrives;
// SpeechThreshold caps to MinSpeechPeak so onset previews immediately.
func lowVarianceSpeech(sec float64) []byte {
	n := int(16000 * sec)
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		t := float64(i) / 16000
		env := 0.85 + 0.15*math.Sin(2*math.Pi*3*t)
		v := int16(1100 * env * math.Sin(2*math.Pi*220*t))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
	}
	return buf
}

func lowEnergyBlip(sec float64) []byte {
	n := int(16000 * sec)
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := int16(350 * math.Sin(2*math.Pi*220*float64(i)/16000))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
	}
	return buf
}

func TestImmediateSteadySpeechStartsPromptly(t *testing.T) {
	updates := make(chan string, 16)
	start := time.Now()
	sess, err := Start(instantTx{}, 16000, Callbacks{OnUpdate: func(s string) {
		select {
		case updates <- s:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Stop()
	go func() { feedTone(sess, lowVarianceSpeech(0.8), 640) }()
	select {
	case <-updates:
		if d := time.Since(start); d > 900*time.Millisecond {
			t.Fatalf("first live update took %v, want < 900ms", d)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("no live update during steady immediate speech")
	}
}

func TestLowEnergyNoiseBlipNeverTranscribed(t *testing.T) {
	var tx countingTx
	updates := make(chan string, 4)
	sess, err := Start(&tx, 16000, Callbacks{OnUpdate: func(s string) {
		select {
		case updates <- s:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	var pcm []byte
	pcm = append(pcm, make([]byte, 6400)...) // 0.2s silence
	pcm = append(pcm, lowEnergyBlip(0.4)...)
	pcm = append(pcm, make([]byte, 12800)...) // 0.4s silence
	sess.Feed(pcm)
	select {
	case u := <-updates:
		t.Fatalf("low-energy blip produced preview %q", u)
	case <-time.After(900 * time.Millisecond):
	}
	if n := tx.calls.Load(); n != 0 {
		t.Fatalf("transcriber called %d times on low-energy blip", n)
	}
	if got := sess.Stop(); got != "" {
		t.Fatalf("final = %q, want empty", got)
	}
	if n := tx.calls.Load(); n != 0 {
		t.Fatalf("final transcriber called %d times on low-energy blip", n)
	}
}

// hallucinateAfterConfirmTx commits "hello", then hallucinates "Yeah."
// when the overlap-only window is re-decoded during the following pause.
type hallucinateAfterConfirmTx struct {
	mu    sync.Mutex
	calls int
}

func (h *hallucinateAfterConfirmTx) Transcribe(context.Context, []byte, steno.AudioFormat) (steno.Transcript, error) {
	h.mu.Lock()
	h.calls++
	n := h.calls
	h.mu.Unlock()
	text := "hello"
	if n > 3 {
		text = "hello Yeah."
	}
	return steno.Transcript{Text: text, Segments: []steno.Segment{{Text: text}}}, nil
}

func TestNoOverlapOnlyDecodeDuringPause(t *testing.T) {
	var tx hallucinateAfterConfirmTx
	var mu sync.Mutex
	var snaps []string
	sess, err := Start(&tx, 16000, Callbacks{OnUpdate: func(s string) {
		mu.Lock()
		snaps = append(snaps, s)
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		feedTone(sess, tonePCM(0.5), 640)
		sil := make([]byte, 640)
		for i := 0; i < 70; i++ { // 1.4s pause
			sess.Feed(sil)
			time.Sleep(20 * time.Millisecond)
		}
	}()
	time.Sleep(1900 * time.Millisecond)
	mu.Lock()
	got := append([]string(nil), snaps...)
	mu.Unlock()
	if len(got) == 0 {
		t.Fatal("no updates emitted")
	}
	for i, s := range got {
		if strings.Contains(s, "Yeah") {
			t.Fatalf("snapshot %d has pause hallucination: %q", i, s)
		}
	}
	sess.Stop()
}

type tailTx struct {
	lens []int
	text string
}

func (t *tailTx) Transcribe(_ context.Context, pcm []byte, _ steno.AudioFormat) (steno.Transcript, error) {
	t.lens = append(t.lens, len(pcm))
	return steno.Transcript{Text: t.text, Segments: []steno.Segment{{Text: t.text}}}, nil
}

func TestFinalizeTailReusesCommittedText(t *testing.T) {
	// 1.5s speech, confirmed through 1s, another 1.5s of speech after it.
	all := tonePCM(3.0)
	tx := &tailTx{text: "hello world"}
	s := &Session{t: tx, rate: 16000, mult: 2.2}
	out, ok := s.finalizeTail(all, "hello", 16000*2*2)
	if !ok {
		t.Fatal("tail finalize fell back")
	}
	if out != "hello world" {
		t.Fatalf("tail final = %q, want %q", out, "hello world")
	}
	if len(tx.lens) == 0 || tx.lens[0] >= len(all) {
		t.Fatalf("tail decoded lengths = %v, all=%d (want only tail)", tx.lens, len(all))
	}
}

func TestFinalizeTailNoFreshSpeechReturnsCommitted(t *testing.T) {
	all := tonePCM(1.0)
	tx := &tailTx{text: "should not run"}
	s := &Session{t: tx, rate: 16000, mult: 2.2}
	out, ok := s.finalizeTail(all, "already done", len(all))
	if !ok || out != "already done" {
		t.Fatalf("no-tail finalize = %q ok=%v", out, ok)
	}
	if len(tx.lens) != 0 {
		t.Fatalf("tail decode ran with no fresh speech: %v", tx.lens)
	}
}

func TestFinalizeTailFreshSpeechWithNoDecodeFallsBack(t *testing.T) {
	all := tonePCM(2.0)
	// Fake transcriber returns no segments, so fresh speech was not covered.
	empty := &emptyTx{}
	s := &Session{t: empty, rate: 16000, mult: 2.2}
	if _, ok := s.finalizeTail(all, "hello", 16000); ok {
		t.Fatal("empty tail decode should fall back to full pass")
	}
}

type emptyTx struct{}

func (emptyTx) Transcribe(context.Context, []byte, steno.AudioFormat) (steno.Transcript, error) {
	return steno.Transcript{}, nil
}
