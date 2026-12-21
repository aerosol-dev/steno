//go:build windows

package audio

import (
	"context"
	"io"
	"sync"
	"time"
)

// Stream is a Windows WASAPI live capture session. ReadChunk blocks until
// converted PCM is available and returns io.EOF after Stop drains capture.
type Stream struct {
	opts   Options
	start  time.Time
	ctx    context.Context
	cancel context.CancelFunc
	sess   *captureSession
	chunks chan []byte

	mu      sync.Mutex
	pending []byte
	total   int
	stopErr error
	stopped bool
}

// StartStream opens WASAPI capture in streaming mode.
func StartStream(ctx context.Context, opts Options) (*Stream, error) {
	opts.fillDefaults()
	if opts.SampleRate != 16000 || opts.Channels != 1 {
		return nil, &captureOptionError{rate: opts.SampleRate, channels: opts.Channels}
	}
	runCtx, cancel := context.WithCancel(ctx)
	s := &Stream{
		opts:   opts,
		start:  time.Now(),
		ctx:    runCtx,
		cancel: cancel,
		chunks: make(chan []byte, 256),
	}
	sink := func(pcm []byte) error {
		select {
		case s.chunks <- pcm:
			return nil
		case <-runCtx.Done():
			return runCtx.Err()
		}
	}
	sess, err := startCapture(runCtx, opts, sink)
	if err != nil {
		cancel()
		return nil, err
	}
	s.sess = sess
	go func() {
		<-sess.done
		close(s.chunks)
	}()
	return s, nil
}

type captureOptionError struct {
	rate     int
	channels int
}

func (e *captureOptionError) Error() string {
	return "audio: WASAPI capture outputs 16 kHz mono"
}

func (s *Stream) sessionErr() error {
	if s.sess == nil {
		return nil
	}
	return s.sess.resultErr()
}

// ReadChunk blocks until converted PCM is available. Returns io.EOF after
// Stop and flush complete.
func (s *Stream) ReadChunk(p []byte) (int, error) {
	s.mu.Lock()
	if len(s.pending) > 0 {
		n := copy(p, s.pending)
		s.pending = s.pending[n:]
		s.total += n
		s.mu.Unlock()
		return n, nil
	}
	s.mu.Unlock()

	chunk, ok := <-s.chunks
	if !ok {
		if err := s.sessionErr(); err != nil && err != context.Canceled {
			return 0, err
		}
		return 0, io.EOF
	}
	n := copy(p, chunk)
	if n < len(chunk) {
		s.mu.Lock()
		s.pending = append(s.pending[:0], chunk[n:]...)
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.total += n
	s.mu.Unlock()
	return n, nil
}

// Stop stops capture, drains the tail and causes ReadChunk to return EOF.
func (s *Stream) Stop() ([]byte, error) {
	s.mu.Lock()
	if s.stopped {
		err := s.stopErr
		s.mu.Unlock()
		return nil, err
	}
	s.stopped = true
	s.mu.Unlock()
	err := s.sess.stop()
	s.mu.Lock()
	s.stopErr = err
	s.mu.Unlock()
	return nil, err
}

// Cancel stops capture immediately and discards unread audio.
func (s *Stream) Cancel() {
	s.cancel()
	_ = s.sess.stop()
}

// Duration is the wall-clock length of audio read so far.
func (s *Stream) Duration() time.Duration {
	s.mu.Lock()
	total := s.total
	s.mu.Unlock()
	return s.opts.Duration(total)
}

// Options returns the normalized options.
func (s *Stream) Options() Options { return s.opts }
