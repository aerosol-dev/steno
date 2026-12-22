//go:build !cgo

package transcribe

import (
	"context"
	"errors"

	"steno"
)

type Options struct {
	Threads int
	UseGPU  bool
}

type Model struct{}

var ErrNoSpeech = errors.New("sys/transcribe: no speech detected")
var ErrNotStreaming = errors.New("sys/transcribe: model does not support streaming")

func HasGPU() bool                         { return false }
func Load(string, Options) (*Model, error) { return nil, errors.New("sys/transcribe: cgo disabled") }
func (m *Model) Close() error              { return nil }
func (m *Model) Backend() string           { return "" }
func (m *Model) SupportsStreaming() bool   { return false }
func (m *Model) SupportsVocabulary() bool  { return false }
func (m *Model) Transcribe(context.Context, []byte, int, []string) ([]steno.Segment, error) {
	return nil, errors.New("sys/transcribe: cgo disabled")
}
func (m *Model) NewStream(context.Context) (*Stream, error) {
	return nil, errors.New("sys/transcribe: cgo disabled")
}

type Snapshot struct {
	Committed string
	Tentative string
	Full      string
	Final     bool
	Revision  int
}

type Stream struct{}

func (s *Stream) Feed(context.Context, []byte) (Snapshot, error) {
	return Snapshot{}, errors.New("sys/transcribe: cgo disabled")
}
func (s *Stream) Finalize(context.Context) (Snapshot, error) {
	return Snapshot{}, errors.New("sys/transcribe: cgo disabled")
}
func (s *Stream) Cancel()      {}
func (s *Stream) Close() error { return nil }
