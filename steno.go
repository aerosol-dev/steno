// Package steno holds the root contracts of the project.
//
// Design rule (learned from go-whisper): the root package contains
// INTERFACES ONLY - no implementation. Everything else depends on these
// small contracts, which keeps the dependency graph pointing inward:
// cmd/ → internal/ → steno (interfaces) → engine/ (implementations).
//
// Go nuance worth knowing: Go idiom usually says "interfaces belong to the
// consumer, keep them tiny" - you won't find big interface hierarchies here.
// A root-level contract is justified only where multiple packages genuinely
// share one seam (engines, in our case), and each interface stays minimal.
package steno

import (
	"context"
	"time"
)

// Segment is one timed piece of transcribed speech.
type Segment struct {
	Text    string        `json:"text"`
	Start   time.Duration `json:"start"`
	End     time.Duration `json:"end"`
	Speaker string        `json:"speaker,omitempty"` // channel labels: "Me", "system"; empty for dictation
}

// Transcript is the result of transcribing one stretch of audio.
type Transcript struct {
	Text     string        `json:"text"` // full text, segments joined
	Language string        `json:"language,omitempty"`
	Segments []Segment     `json:"segments,omitempty"`
	Duration time.Duration `json:"duration"`
}

// AudioFormat describes the PCM the caller is holding.
// We standardize on what our capture layer produces so engines don't
// each need format negotiation: 16 kHz, mono, signed 16-bit little-endian.
type AudioFormat struct {
	SampleRate int // always 16000 for v1; a constant, kept as a field for clarity
	Channels   int // always 1 (mono) for v1
}

// Transcriber turns PCM audio into text. Implementations live in engine/.
//
// ctx governs cancellation: a slow transcription must abort promptly when
// the context is canceled (e.g. the user cancels a recording). Every
// blocking call in an implementation should select on ctx.Done().
type Transcriber interface {
	// Transcribe transcribes PCM audio per AudioFormat's standard format.
	// Implementations must be safe for sequential use; concurrent use is
	// NOT guaranteed (models are stateful) - the daemon serializes calls.
	Transcribe(ctx context.Context, pcm []byte, format AudioFormat) (Transcript, error)
}

// Engine manages the lifecycle of a speech model: locate/load it, hand out
// a ready Transcriber, and free resources (VRAM/RAM) on demand.
//
// Separating Engine (lifecycle) from Transcriber (inference) mirrors
// go-whisper and keeps two concerns testable independently: a fake Engine
// can return a fake Transcriber without any audio code involved.
type Engine interface {
	// Name identifies the engine in logs and config ("parakeet", "whispercpp").
	Name() string

	// Load prepares the model named by the engine's configuration and
	// returns a Transcriber backed by it. Load may download nothing in v1:
	// models are user-provided or bundled paths on disk.
	Load(ctx context.Context) (Transcriber, error)

	// Unload frees model resources. Callers use this for the idle-unload
	// timer (same idea as hyprwhspr's model unload).
	Unload() error

	// Loaded reports whether Load has succeeded and Unload hasn't run.
	Loaded() bool
}

// StreamSnapshot is one incremental streaming text view. Committed is an
// append-only prefix safe to show in normal color. Tentative is the volatile
// suffix that may change on the next feed and is shown dimmed in the bar.
// Text is the authoritative final transcript once Final is true.
type StreamSnapshot struct {
	Committed string
	Tentative string
	Text      string
	Final     bool
}

// StreamSession is one in-progress streaming transcription.
type StreamSession interface {
	Feed(ctx context.Context, pcm []byte) (StreamSnapshot, error)
	Finalize(ctx context.Context) (StreamSnapshot, error)
	Cancel()
	Close() error
}

// StreamingTranscriber is implemented by engines that can transcribe
// incrementally (for example Parakeet Unified English through
// transcribe.cpp). Callers fall back to the rolling live loop otherwise.
type StreamingTranscriber interface {
	NewStream(ctx context.Context) (StreamSession, error)
}

// Compile-time interface checks (idiomatic Go): if an implementation drifts
// from the interface, the build breaks at these lines instead of at runtime.
// We add them as implementations appear.
//
//	var _ steno.Engine = (*parakeet.Engine)(nil)
