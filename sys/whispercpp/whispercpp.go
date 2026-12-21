//go:build cgo

// Package whispercpp is steno's sys-layer adapter over the official
// whisper.cpp Go bindings (vendored in third_party/whisper.cpp/bindings/go).
//
// WHY THIS LAYER EXISTS (the cgo story):
//
// The neural network runs in C++ (libwhisper + libggml, built with Vulkan
// into third_party/toolchain). Go cannot call C++ directly - cgo is the
// bridge, and the first-party bindings already solved the hard part: the
// whisper.h function surface, struct marshalling, and callback plumbing.
// What they do NOT provide is steno-shaped types - so this adapter:
//
//	captures PCM (s16 bytes) ──▶ converts to f32 samples ──▶ Process()
//	                                                            │
//	        steno.Segment ◀── maps ◀── whisper.Segment ◀── whisper_full()
//
// MEMORY RULES worth remembering (the cgo hazards, handled by the bindings
// here but real for any cgo work):
//   - the C side owns the model; we hold a handle and MUST Close it (GC does
//     not follow pointers into C)
//   - Go memory passed INTO C (our sample slice) must stay valid and pinned
//     for the duration of the call - the bindings copy before calling
//     whisper_full, which is the safe pattern
//   - a crash inside C takes down the whole process; hence the fake-engine
//     testing rule in AGENTS.md
//
// Build note: this package only links when CGO_CFLAGS/CGO_LDFLAGS point at
// third_party/toolchain (see the repo Makefile). `CGO_ENABLED=0` builds
// exclude it - the reason cmd/steno (control-only) must never import here.
package whispercpp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"

	bindings "github.com/ggerganov/whisper.cpp/bindings/go/pkg/whisper"

	"steno"
)

// Model is a loaded whisper.cpp model plus one ready context.
// Not safe for concurrent use (whisper contexts are stateful) - callers
// serializes transcription jobs.
type Model struct {
	model bindings.Model
	ctx   bindings.Context
	opts  Options
}

// Options for Load/Transcribe.
type Options struct {
	Language  string // "en", "auto", ... (whisper.cpp language codes)
	Threads   int    // default: runtime.NumCPU()
	Translate bool   // translate output to English (model must support it)
}

func (o *Options) fillDefaults() {
	if o.Language == "" {
		o.Language = "en"
	}
	if o.Threads == 0 {
		o.Threads = runtime.NumCPU()
	}
}

// Load opens the model file and prepares an inference context.
// Slow path: reads the whole model, initializes the Vulkan backend.
func Load(modelPath string, opts Options) (*Model, error) {
	opts.fillDefaults()

	model, err := bindings.New(modelPath)
	if err != nil {
		return nil, fmt.Errorf("sys/whispercpp: load model: %w", err)
	}
	ctx, err := model.NewContext()
	if err != nil {
		_ = model.Close()
		return nil, fmt.Errorf("sys/whispercpp: context: %w", err)
	}
	if err := ctx.SetLanguage(opts.Language); err != nil {
		_ = model.Close()
		return nil, fmt.Errorf("sys/whispercpp: language %q: %w", opts.Language, err)
	}
	if opts.Translate {
		ctx.SetTranslate(true)
	}
	ctx.SetThreads(uint(opts.Threads))

	return &Model{model: model, ctx: ctx, opts: opts}, nil
}

// Close frees the model. Required - the C side is invisible to the GC.
func (m *Model) Close() error {
	if m.model != nil {
		return m.model.Close()
	}
	return nil
}

// ErrNoSpeech is returned when inference completed but produced no text
// (silence/noise). Callers treat it as an expected outcome, not a failure.
var ErrNoSpeech = errors.New("sys/whispercpp: no speech detected")

// Transcribe converts captured s16le PCM into segments.
// ctx governs cancellation between callback invocations; whisper_full itself
// is a long C call and cannot be interrupted mid-run (a cgo reality - keep
// recordings short or chunk them).
func (m *Model) Transcribe(_ context.Context, pcmS16 []byte, sampleRate int) ([]steno.Segment, error) {
	if m.ctx == nil {
		return nil, errors.New("sys/whispercpp: model not loaded")
	}

	samples, err := s16ToFloat32(pcmS16)
	if err != nil {
		return nil, err
	}
	if len(samples) == 0 {
		return nil, ErrNoSpeech
	}

	if err := m.ctx.Process(samples, nil, nil, nil); err != nil {
		return nil, fmt.Errorf("sys/whispercpp: process: %w", err)
	}

	var segs []steno.Segment
	for {
		seg, err := m.ctx.NextSegment()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("sys/whispercpp: segment: %w", err)
		}
		segs = append(segs, steno.Segment{
			Text:  strings.TrimSpace(seg.Text),
			Start: seg.Start,
			End:   seg.End,
		})
	}
	if len(segs) == 0 {
		return nil, ErrNoSpeech
	}
	return segs, nil
}

// s16ToFloat32 converts little-endian s16 PCM to the normalized f32 samples
// the engine expects (÷32768 → range [-1, 1]).
func s16ToFloat32(pcm []byte) ([]float32, error) {
	if len(pcm)%2 != 0 {
		return nil, errors.New("sys/whispercpp: odd-length s16 buffer")
	}
	out := make([]float32, len(pcm)/2)
	for i := range out {
		v := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		out[i] = float32(v) / 32768.0
	}
	return out, nil
}
