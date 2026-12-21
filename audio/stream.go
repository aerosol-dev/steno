//go:build !windows

// Streaming capture: chunks arrive via Read as the subprocess produces
// them - the StdoutPipe + reader pattern (the one audio.go deferred to
// "phase 3": we process audio WHILE it's being captured instead of after).
//
// ReadChunk blocks until data or error, so the caller's feed loop is a
// plain for-loop. Stop() flushes the tail: SIGINT → drain what's left in
// the pipe → Wait → return the complete PCM.
package audio

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Stream is one live recording session.
type Stream struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	pipe   io.ReadCloser
	opts   Options

	mu      sync.Mutex
	buf     bytes.Buffer
	total   int
	stopped bool
}

// StartStream launches a capture subprocess in streaming mode.
func StartStream(ctx context.Context, opts Options) (*Stream, error) {
	opts.fillDefaults()
	ctx, cancel := context.WithCancel(ctx)

	cmd, err := startCommand(ctx, opts)
	if err != nil {
		cancel()
		return nil, err
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	return &Stream{
		cmd:    cmd,
		cancel: cancel,
		pipe:   pipe,
		opts:   opts,
	}, nil
}

// ReadChunk blocks until the next PCM bytes arrive. Returns io.EOF when the
// capture subprocess has exited and its output is fully drained.
func (s *Stream) ReadChunk(p []byte) (int, error) {
	n, err := s.pipe.Read(p)
	s.mu.Lock()
	s.total += n
	s.mu.Unlock()
	return n, err
}

// Stop asks the tool to flush (SIGINT), drains the pipe, waits for exit,
// and returns the complete PCM. ReadChunk returns io.EOF afterwards.
func (s *Stream) Stop() ([]byte, error) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return s.buf.Bytes(), nil
	}
	s.stopped = true
	s.mu.Unlock()

	if s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(sigInt())
	}
	rest, _ := io.ReadAll(s.pipe)
	s.buf.Write(rest)
	waitErr := s.cmd.Wait()

	s.mu.Lock()
	total := s.total
	s.mu.Unlock()
	// In streaming mode the caller consumed bytes live via ReadChunk - an
	// empty drain here is normal (the tail was already read). Only a stream
	// that produced NOTHING is a failure.
	if total == 0 && s.buf.Len() == 0 {
		if waitErr != nil {
			return nil, fmt.Errorf("audio: capture failed: %w", waitErr)
		}
		return nil, fmt.Errorf("audio: capture produced no audio")
	}
	return s.buf.Bytes(), nil
}

// Cancel hard-kills the capture. Discards audio.
func (s *Stream) Cancel() {
	s.cancel()
	_, _ = s.Stop()
}

// Duration is the length of audio captured so far.
func (s *Stream) Duration() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opts.Duration(s.total)
}

// Options returns the normalized options.
func (s *Stream) Options() Options { return s.opts }
