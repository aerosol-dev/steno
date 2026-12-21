//go:build windows && !cgo

package whispercpp

import (
	"context"
	"errors"

	"steno"
)

// Options mirrors the cgo implementation.
type Options struct {
	Language  string
	Threads   int
	Translate bool
}

// Model is the placeholder used by the non-cgo Windows skeleton build.
type Model struct{}

// Load reports that the Windows engine DLLs are not built into this binary yet.
func Load(string, Options) (*Model, error) {
	return nil, errors.New("sys/whispercpp: Windows engine DLL not linked in this build")
}

// Close releases the model.
func (m *Model) Close() error { return nil }

// Transcribe reports that inference is unavailable in the skeleton build.
func (m *Model) Transcribe(context.Context, []byte, int) ([]steno.Segment, error) {
	return nil, errors.New("sys/whispercpp: Windows engine DLL not linked in this build")
}

// ErrNoSpeech is returned when inference produced no segments.
var ErrNoSpeech = errors.New("sys/whispercpp: no speech detected")
