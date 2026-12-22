// Package parakeet implements steno.Engine on top of Parakeet TDT and
// Unified English models. GGUF models run through transcribe.cpp (streaming
// when the model supports it); legacy .bin models keep the older whisper.cpp
// Parakeet context so existing downloads stay usable.
package parakeet

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"steno"
	"steno/live"
	legacy "steno/sys/parakeet"
	tr "steno/sys/transcribe"
)

// Engine manages one local Parakeet model.
type Engine struct {
	modelPath string
	language  string
	useGPU    bool

	mu     sync.Mutex
	legacy *legacy.Model
	model  *tr.Model
	speech steno.Transcriber
}

// New returns an inert in-process CPU engine; call Load to bring the model
// up. This is the safe fallback for GUI processes; GPU runs in the
// separate steno-asr-worker subprocess.
func New(modelPath, language string) *Engine {
	return NewWithOptions(modelPath, language, false)
}

// NewWithOptions selects the GPU backend. Only use in a non-GTK process:
// ggml-Vulkan inside GTK/WebKit segfaults gtk_main.
func NewWithOptions(modelPath, language string, useGPU bool) *Engine {
	return &Engine{modelPath: modelPath, language: language, useGPU: useGPU}
}

// Name implements steno.Engine.
func (e *Engine) Name() string { return "parakeet" }

// Backend reports the runtime backend of the loaded model ("vulkan" or
// "cpu") once Load has succeeded.
func (e *Engine) Backend() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.model != nil {
		return e.model.Backend()
	}
	return ""
}

// Load brings the model up and returns the Transcriber.
func (e *Engine) Load(ctx context.Context) (steno.Transcriber, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.speech != nil {
		return e.speech, nil
	}
	if useLegacyModel(e.modelPath) {
		m, err := legacy.Load(e.modelPath, legacy.Options{UseGPU: e.useGPU})
		if err != nil {
			return nil, err
		}
		e.legacy = m
		e.speech = legacyTranscriber{m}
		return e.speech, nil
	}
	m, err := tr.Load(e.modelPath, tr.Options{UseGPU: e.useGPU})
	if err != nil {
		return nil, err
	}
	e.model = m
	e.speech = &transcribeTranscriber{m: m}
	return e.speech, nil
}

// useLegacyModel detects the legacy GGML Parakeet .bin format. transcribe.cpp
// reads GGUF; old downloads stay supported through the older context.
func useLegacyModel(path string) bool {
	if strings.HasSuffix(strings.ToLower(path), ".bin") {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var magic [4]byte
	n, err := f.Read(magic[:])
	if err != nil || n < 4 {
		return false
	}
	return string(magic[:]) == "ggml"
}

// Unload frees model resources.
func (e *Engine) Unload() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var err error
	if e.model != nil {
		err = e.model.Close()
		e.model = nil
	}
	if e.legacy != nil {
		if lerr := e.legacy.Close(); err == nil {
			err = lerr
		}
		e.legacy = nil
	}
	e.speech = nil
	return err
}

// Loaded implements steno.Engine.
func (e *Engine) Loaded() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.speech != nil
}

// StartLive begins the shared rolling live loop. Streaming models are
// preferred by the bar controller through StreamingTranscriber.
func (e *Engine) StartLive(cbs live.Callbacks) (*live.Session, error) {
	tx, err := e.Load(context.Background())
	if err != nil {
		return nil, err
	}
	return live.Start(tx, 16000, cbs)
}

// transcriber adapts the new transcribe.cpp model to steno.Transcriber and
// steno.StreamingTranscriber.
type transcribeTranscriber struct{ m *tr.Model }

func (t *transcribeTranscriber) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	segs, err := t.m.Transcribe(ctx, pcm, format.SampleRate, nil)
	dur := time.Duration(len(pcm)/2) * time.Second / time.Duration(format.SampleRate)
	if errors.Is(err, tr.ErrNoSpeech) {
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
	return steno.Transcript{Text: strings.TrimSpace(b.String()), Duration: dur, Segments: segs}, nil
}

func (t *transcribeTranscriber) NewStream(ctx context.Context) (steno.StreamSession, error) {
	s, err := t.m.NewStream(ctx)
	if err != nil {
		return nil, err
	}
	return &trStream{s: s}, nil
}

func (t *transcribeTranscriber) SupportsStreaming() bool  { return t.m.SupportsStreaming() }
func (t *transcribeTranscriber) SupportsVocabulary() bool { return t.m.SupportsVocabulary() }

type trStream struct{ s *tr.Stream }

func (s *trStream) Feed(ctx context.Context, pcm []byte) (steno.StreamSnapshot, error) {
	snap, err := s.s.Feed(ctx, pcm)
	if err != nil {
		return steno.StreamSnapshot{}, err
	}
	return fromTR(snap), nil
}

func (s *trStream) Finalize(ctx context.Context) (steno.StreamSnapshot, error) {
	snap, err := s.s.Finalize(ctx)
	if err != nil {
		return steno.StreamSnapshot{}, err
	}
	out := fromTR(snap)
	out.Final = true
	if out.Text == "" {
		out.Text = strings.TrimSpace(out.Committed + " " + out.Tentative)
	}
	return out, nil
}

func (s *trStream) Cancel()      { s.s.Cancel() }
func (s *trStream) Close() error { return s.s.Close() }

func fromTR(snap tr.Snapshot) steno.StreamSnapshot {
	return steno.StreamSnapshot{
		Committed: snap.Committed,
		Tentative: snap.Tentative,
		Text:      strings.TrimSpace(snap.Full),
		Final:     snap.Final,
	}
}

// legacyTranscriber adapts the old sys/parakeet context.
type legacyTranscriber struct{ m *legacy.Model }

func (t legacyTranscriber) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	segs, err := t.m.Transcribe(ctx, pcm, format.SampleRate)
	dur := time.Duration(len(pcm)/2) * time.Second / time.Duration(format.SampleRate)
	if errors.Is(err, legacy.ErrNoSpeech) {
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
	return steno.Transcript{Text: strings.TrimSpace(b.String()), Duration: dur, Segments: segs}, nil
}

var _ steno.Transcriber = (*transcribeTranscriber)(nil)
var _ steno.StreamingTranscriber = (*transcribeTranscriber)(nil)
var _ steno.Transcriber = legacyTranscriber{}
var _ steno.Engine = (*Engine)(nil)
