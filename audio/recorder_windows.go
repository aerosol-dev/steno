//go:build windows

package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Recorder is a Windows WASAPI recording session: Start once, then Stop
// returns the accumulated 16 kHz mono s16le PCM.
type Recorder struct {
	opts  Options
	start time.Time
	sess  *captureSession

	mu      sync.Mutex
	buf     bytes.Buffer
	stopped bool
	stopErr error
}

// Start begins microphone capture with WASAPI.
func Start(ctx context.Context, opts Options) (*Recorder, error) {
	opts.fillDefaults()
	if opts.SampleRate != 16000 || opts.Channels != 1 {
		return nil, fmt.Errorf("audio: WASAPI capture outputs 16 kHz mono, got %d Hz %d channels", opts.SampleRate, opts.Channels)
	}
	r := &Recorder{opts: opts, start: time.Now()}
	sess, err := startCapture(ctx, opts, func(pcm []byte) error {
		r.mu.Lock()
		r.buf.Write(pcm)
		r.mu.Unlock()
		return nil
	})
	if err != nil {
		return nil, err
	}
	r.sess = sess
	return r, nil
}

// Stop finishes capture and returns all recorded PCM.
func (r *Recorder) Stop() ([]byte, error) {
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return nil, errors.New("audio: recorder already stopped")
	}
	r.stopped = true
	r.mu.Unlock()
	err := r.sess.stop()
	r.mu.Lock()
	data := append([]byte(nil), r.buf.Bytes()...)
	r.mu.Unlock()
	if err != nil {
		return data, err
	}
	if len(data) == 0 {
		return nil, errors.New("audio: capture produced no audio")
	}
	return data, nil
}

// Cancel stops capture and discards the recording.
func (r *Recorder) Cancel() {
	r.mu.Lock()
	r.stopped = true
	r.mu.Unlock()
	if r.sess != nil {
		_ = r.sess.stop()
	}
	r.mu.Lock()
	r.buf.Reset()
	r.mu.Unlock()
}

// Duration is how long was recorded so far (or was before Stop).
func (r *Recorder) Duration() time.Duration {
	r.mu.Lock()
	n := r.buf.Len()
	r.mu.Unlock()
	return r.opts.Duration(n)
}

// Elapsed is wall-clock time since Start.
func (r *Recorder) Elapsed() time.Duration { return time.Since(r.start) }

// Options returns the normalized options.
func (r *Recorder) Options() Options { return r.opts }
