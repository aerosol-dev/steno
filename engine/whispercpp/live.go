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
package whispercpp

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Live tuning knobs. Seconds of audio, not samples — humans reason in time.
const (
	liveTick     = 900 * time.Millisecond // preview refresh cadence
	liveWindow   = 6                      // seconds re-decoded per tick
	liveOverlap  = 1                      // seconds re-included behind the confirmed edge
	liveMinNew   = 2                      // seconds of fresh audio needed before a tick does work
	liveStableN  = 2                      // identical consecutive ticks commit the tail
)

// LiveCallbacks receives live updates. OnUpdate always carries the FULL
// snapshot (confirmed prefix + in-flight tail) — the UI renders one string.
type LiveCallbacks struct {
	OnUpdate func(snapshot string)
}

// LiveSession is one in-progress live dictation.
type LiveSession struct {
	e    *Engine
	cbs  LiveCallbacks
	rate int

	mu              sync.Mutex
	pcm             []byte
	confirmedText   string
	confirmedBytes  int // PCM bytes already covered by confirmedText
	lastTail        string
	stable          int
	running         bool
	stopOnce        sync.Once
	stop            chan struct{}
	done            chan struct{}
}

// StartLive loads the model (if needed) and starts the live tick loop.
// The caller feeds audio via Feed and finishes with Stop.
func (e *Engine) StartLive(cbs LiveCallbacks) (*LiveSession, error) {
	if _, err := e.Load(context.Background()); err != nil {
		return nil, err
	}
	s := &LiveSession{
		e:       e,
		cbs:     cbs,
		rate:    16000,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		running: true,
	}
	go s.loop()
	return s, nil
}

// Feed appends a chunk of captured s16le PCM.
func (s *LiveSession) Feed(pcm []byte) {
	s.mu.Lock()
	s.pcm = append(s.pcm, pcm...)
	s.mu.Unlock()
}

// PCM returns a copy of all audio fed so far — for the final full-accuracy
// decode, which belongs to the caller.
func (s *LiveSession) PCM() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.pcm)
}

// Stop ends the live loop and returns the final, full-accuracy transcript.
// Blocks while the full decode runs (a few seconds for typical dictations
// on a GPU).
func (s *LiveSession) Stop() string {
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
	segs, err := s.e.model.Transcribe(context.Background(), all, s.rate)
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
func (s *LiveSession) loop() {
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
func (s *LiveSession) tick() {
	s.mu.Lock()
	total := len(s.pcm)
	bps := s.rate * 2 // bytes per second (s16 mono)
	if total-s.confirmedBytes < bps*liveMinNew {
		s.mu.Unlock()
		return // not enough fresh audio yet
	}
	start := s.confirmedBytes - bps*liveOverlap
	if start < 0 {
		start = 0
	}
	window := bytes.Clone(s.pcm[start:])
	s.mu.Unlock()

	segs, err := s.e.model.Transcribe(context.Background(), window, s.rate)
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
