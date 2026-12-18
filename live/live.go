// Live dictation: chunked re-decode over the same whisper.cpp context.
//
// Whisper-family models are encoder-decoders — they don't stream token by
// token. The industry pattern (Wispr Flow, OpenWhisper live preview) is what
// this file implements: re-decode a rolling WINDOW of recent audio every
// tick; when the tail text stabilizes (same across 2 ticks) or ends a
// sentence, COMMIT it into the confirmed prefix; emit confirmed + in-flight
// tail as one snapshot string for the UI.
//
// Guarantees:
//   - Stop() re-transcribes the ENTIRE recording once at full accuracy and
//     returns that as the final text. The live preview never degrades the
//     result — worst case it was slightly wrong and got corrected at stop.
//   - Feed() is safe to call from the capture goroutine at any rate.
//
// The stabilization heuristic is intentionally simple. Known limits: a
// sentence genuinely repeated twice in a row can merge; sub-word commits
// can duplicate a word at the overlap edge. Tune after listening to real
// sessions — do not add ML here.
package live

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"steno"
)

// Live tuning knobs. Seconds of audio, not samples — humans reason in time.
const (
	liveTick    = 350 * time.Millisecond // preview refresh cadence (was 900ms — first words took ~3s)
	liveWindow  = 6                      // seconds re-decoded per tick
	liveOverlap = 1                      // seconds re-included behind the confirmed edge
	liveMinNew  = 0.3                    // seconds of fresh audio before a tick does work (was 2s!)
	liveStableN = 2                      // identical consecutive ticks commit the tail
)

// Callbacks receives live updates. OnUpdate always carries the FULL
// snapshot (confirmed prefix + in-flight tail) — the UI renders one string.
type Callbacks struct {
	OnUpdate func(snapshot string)
}

// LiveSession is one in-progress live dictation.
type Session struct {
	t    steno.Transcriber // model MUST be loaded before Start
	rate int
	cbs  Callbacks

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
	s := &Session{
		t:       t,
		rate:    rate,
		cbs:     cbs,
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

// PCM returns a copy of all audio fed so far — for the final full-accuracy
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
	result, err := s.t.Transcribe(context.Background(), all, steno.AudioFormat{
		SampleRate: s.rate,
		Channels:   1,
	})
	if err != nil || len(result.Segments) == 0 {
		return fallback
	}
	segs := result.Segments
	if err != nil || len(segs) == 0 {
		return fallback // preview text is better than nothing
	}
	var b strings.Builder
	for _, sg := range segs {
		b.WriteString(strings.TrimSpace(sg.Text))
		b.WriteString(" ")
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
	window := bytes.Clone(s.pcm[start:])
	s.mu.Unlock()

	result, err := s.t.Transcribe(context.Background(), window, steno.AudioFormat{
		SampleRate: s.rate,
		Channels:   1,
	})
	if err != nil {
		return // s.mu is NOT held here — unlocking it was a guaranteed panic
	}
	segs := result.Segments
	if err != nil || len(segs) == 0 {
		return // decode hiccups are skipped; next tick tries again
	}
	var parts []string
	for _, sg := range segs {
		parts = append(parts, strings.TrimSpace(sg.Text))
	}
	text := strings.Join(parts, " ")
	text = stripOverlapPrefix(text, s.confirmedText)

	s.mu.Lock()
	if text == s.lastTail {
		s.stable++
	} else {
		s.stable = 0
	}
	s.lastTail = text

	commit := s.stable >= liveStableN || endsWithSentence(text)
	snapshot := strings.TrimSpace(s.confirmedText + " " + text)
	if commit {
		s.confirmedText = strings.TrimSpace(s.confirmedText + " " + text)
		s.confirmedBytes = total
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
// Word-level, capped at 4 words, lowercased compare — good enough for a
// 1-second overlap and refreshes every tick anyway.
func stripOverlapPrefix(tail, confirmed string) string {
	cw := strings.Fields(strings.ToLower(strings.TrimSpace(confirmed)))
	tw := strings.Fields(strings.TrimSpace(tail))
	for k := min(4, len(tw), len(cw)); k >= 1; k-- {
		tailWords := cw[len(cw)-k:]
		match := true
		for i := range tailWords {
			if tw[i] != tailWords[i] {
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

// endsWithSentence reports whether text looks finished: sentence-final
// punctuation (whisper emits punctuation in the source language; these are
// the common ones).
func endsWithSentence(text string) bool {
	t := strings.TrimRight(text, " \t\n")
	if t == "" {
		return false
	}
	// Decode the last RUNE — byte indexing breaks on multi-byte punctuation
	// ('。' is three bytes in UTF-8).
	r, _ := utf8.DecodeLastRuneInString(t)
	switch r {
	case '.', '!', '?', '。', '！', '？':
		return true
	}
	return false
}
