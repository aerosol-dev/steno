// Package parakeet implements steno.Engine on top of sys/parakeet —
// NVIDIA Parakeet TDT (single-pass transducer), the dictation engine:
// ~90 ms for a 3-second clip on the GPU, excellent English accuracy.
//
// Same lifecycle contract as engine/whispercpp. StartLive is supported via
// the shared live loop (and the transducer architecture makes window
// re-decodes cheap — live previews are unusually smooth here).
package parakeet

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"steno"
	"steno/live"
	sys "steno/sys/parakeet"
)

// Engine manages the local Parakeet model.
type Engine struct {
	modelPath string
	// language is accepted for interface symmetry but unused: Parakeet v3
	// is a multilingual transducer with no language hint parameter.
	language string

	mu     sync.Mutex
	model  *sys.Model
	speech steno.Transcriber
}

// New returns an inert engine; call Load to bring the model up.
func New(modelPath, language string) *Engine {
	return &Engine{modelPath: modelPath, language: language}
}

// Name implements steno.Engine.
func (e *Engine) Name() string { return "parakeet" }

// Load brings the model up and returns the Transcriber.
func (e *Engine) Load(ctx context.Context) (steno.Transcriber, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.model != nil {
		return e.speech, nil
	}
	// CPU ONLY inside this engine. The parakeet-cli bridge subprocess keeps
	// GPU (no GUI there — verified ~90ms/3s-clip), but ggml-Vulkan decodes
	// inside a GTK/WebKit process (the panel) segfault gtk_main within
	// seconds — reproducible SIGSEGV, driver-level interference. Parakeet
	// CPU handles dictation scale fine (dbg-verified, identical accuracy,
	// ~0.3-1s per dictation-length decode).
	m, err := sys.Load(e.modelPath, sys.Options{UseGPU: false})
	if err != nil {
		return nil, err
	}
	e.model = m
	e.speech = transcriber{m}
	return e.speech, nil
}

// Unload frees model resources.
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
