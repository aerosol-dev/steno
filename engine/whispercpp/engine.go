// Package whispercpp implements steno.Engine on top of sys/whispercpp —
// local, in-process, GPU-accelerated transcription.
//
// Lifecycle contract (steno.Engine):
//
//	New(modelPath, language) → Engine (inert)
//	Load()                   → model into VRAM, Transcriber ready
//	Transcriber.Transcribe() → inference (sequential; contexts are stateful)
//	Unload()                 → free VRAM (idle-unload timer's job later)
//
// Live dictation: StartLive wraps the loaded transcriber in the shared
// live.Session loop (chunked re-decode — see package live).
package whispercpp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"steno"
	"steno/live"
	sys "steno/sys/whispercpp"
)

// Engine manages the local whisper.cpp model.
type Engine struct {
	modelPath string
	language  string

	mu     sync.Mutex
	model  *sys.Model
	speech steno.Transcriber
}

// New returns an inert engine; call Load to bring the model up.
func New(modelPath, language string) *Engine {
	return &Engine{modelPath: modelPath, language: language}
}

// Name implements steno.Engine.
func (e *Engine) Name() string { return "whispercpp" }

// Load brings the model into GPU memory and returns the Transcriber.
// Sequential-safe: concurrent Loads no-op (the mutex makes double-load
// harmless — the daemon calls Load defensively).
func (e *Engine) Load(ctx context.Context) (steno.Transcriber, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.model != nil {
		return e.speech, nil
	}
	m, err := sys.Load(e.modelPath, sys.Options{Language: e.language})
	if err != nil {
		return nil, err
	}
	e.model = m
	e.speech = transcriber{m}
	return e.speech, nil
}

// Unload frees model resources (VRAM release).
func (e *Engine) Unload() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.model == nil {
		return nil
	}
	err := e.model.Close()
	e.model = nil
	e.speech = nil
	return err
}

// Loaded implements steno.Engine.
func (e *Engine) Loaded() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.model != nil
}

// StartLive begins the shared live loop over this engine's transcriber.
func (e *Engine) StartLive(cbs live.Callbacks) (*live.Session, error) {
	tx, err := e.Load(context.Background())
	if err != nil {
		return nil, err
	}
	sess, err := live.Start(tx, 16000, cbs)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

// transcriber adapts sys.Model to steno.Transcriber.
type transcriber struct{ m *sys.Model }

// Transcribe implements steno.Transcriber. Silence maps to an empty
// transcript — callers decide whether that's worth reporting.
func (t transcriber) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	segs, err := t.m.Transcribe(ctx, pcm, format.SampleRate)
	dur := time.Duration(len(pcm)/2) * time.Second / time.Duration(format.SampleRate)
	if errors.Is(err, sys.ErrNoSpeech) {
		return steno.Transcript{Duration: dur}, nil
	}
	if err != nil {
		return steno.Transcript{}, err
	}
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.Text)
		b.WriteString(" ")
	}
	return steno.Transcript{
		Text:     strings.TrimSpace(b.String()),
		Duration: dur,
		Segments: segs,
	}, nil
}

var _ steno.Transcriber = transcriber{}
var _ steno.Engine = (*Engine)(nil)
