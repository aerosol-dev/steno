// Package audio is steno's capture facade.
//
// The platform-specific part is deliberately tiny: WHICH command produces
// PCM on this OS (see capture_linux.go / capture_other.go). Everything
// shared - the Recorder lifecycle, buffering, WAV export - lives here and
// compiles on every OS.
//
// Standard wire format for the whole project: 16 kHz, mono, signed 16-bit
// little-endian PCM. Capture produces it; engines consume it; nothing in
// between negotiates formats.
//
// Go lessons in this package: exec.CommandContext lifecycle, why Stdout-as-
// io.Writer + Wait() is the safe subprocess pattern, graceful SIGINT vs
// context cancellation, and binary encoding in wav.go.
package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// Options configures one recording session.
type Options struct {
	// Device is the OS-specific capture target. Empty = system default.
	// On PipeWire this is a node id or name passed to pw-record --target;
	// on PulseAudio fallback, a source name for parec --device.
	// For system-audio capture (phase 2), set this to "<sink>.monitor".
	Device string

	SampleRate int // 16000 in v1
	Channels   int // 1 (mono) in v1
}

func (o *Options) fillDefaults() {
	if o.SampleRate == 0 {
		o.SampleRate = 16000
	}
	if o.Channels == 0 {
		o.Channels = 1
	}
}

// Duration converts a PCM byte count into wall-clock length.
func (o Options) Duration(pcmBytes int) time.Duration {
	bytesPerFrame := o.Channels * 2 // s16le: 2 bytes per sample per channel
	frames := pcmBytes / bytesPerFrame
	return time.Duration(frames) * time.Second / time.Duration(o.SampleRate)
}

// Recorder is one recording session: Start once, then Stop (graceful) or
// Cancel (abort). Stop returns the accumulated PCM.
type Recorder struct {
	opts Options

	cmd    *exec.Cmd
	cancel context.CancelFunc // kills the subprocess (context cancellation path)

	buf *bytes.Buffer
	mu  sync.Mutex

	done  bool
	start time.Time
}

// Start launches a capture subprocess and begins buffering PCM.
// The returned Recorder is safe to Stop from another goroutine
// (e.g. a timer or a keypress watcher).
func Start(ctx context.Context, opts Options) (*Recorder, error) {
	opts.fillDefaults()

	// Child context: Cancel() cancels it, which CommandContext responds to
	// by killing the process. Parent cancellation (Ctrl+C on the whole app)
	// flows through automatically.
	ctx, cancel := context.WithCancel(ctx)

	cmd, err := startCommand(ctx, opts)
	if err != nil {
		cancel()
		return nil, err
	}

	// Why *bytes.Buffer as Stdout and no reader goroutine of our own:
	// when Stdout is an io.Writer (not an *os.File), the exec package
	// spawns its own copying goroutine and streams subprocess output into
	// the writer for us - but ONLY while cmd.Wait() runs. Forgetting Wait()
	// is the classic bug: the pipe fills, the recorder blocks.
	//
	// (The alternative - cmd.StdoutPipe() + a reader goroutine + Wait AFTER
	// the reader hits EOF - is what live transcription will use in phase 3,
	// when we process chunks as they arrive instead of buffering.)
	buf := &bytes.Buffer{}
	cmd.Stdout = buf
	// Surface tool errors (missing device, denied mic) in the terminal too.
	cmd.Stderr = os.Stderr

	rec := &Recorder{
		opts:   opts,
		cmd:    cmd,
		cancel: cancel,
		buf:    buf,
		start:  time.Now(),
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start %s: %w", filepath.Base(cmd.Path), err)
	}
	return rec, nil
}

// Stop asks the capture tool to finish gracefully (SIGINT - parec/pw-record
// flush their buffers and exit cleanly, exactly like pressing Ctrl+C in a
// terminal), waits for it, and returns the PCM bytes.
//
// A nonzero exit caused by our own SIGINT is not an error: what matters is
// whether we captured audio.
func (r *Recorder) Stop() ([]byte, error) {
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		return nil, errors.New("audio: recorder already stopped")
	}
	r.done = true
	r.mu.Unlock()

	if r.cmd.Process != nil {
		// Signal can fail if the process already exited - that's fine.
		_ = r.cmd.Process.Signal(sigInt())
	}
	waitErr := r.cmd.Wait() // returns only after stdout copying finished

	if r.buf.Len() == 0 {
		if waitErr != nil {
			return nil, fmt.Errorf("audio: capture failed: %w", waitErr)
		}
		return nil, errors.New("audio: capture produced no audio")
	}
	return r.buf.Bytes(), nil
}

// Cancel hard-kills the subprocess (the context cancellation path) and
// discards the recording. Safe to call multiple times.
func (r *Recorder) Cancel() {
	r.cancel()
	_, _ = r.Stop()
}

// Duration is how long the recording is so far (or was, after Stop).
func (r *Recorder) Duration() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opts.Duration(r.buf.Len())
}

// Elapsed is wall-clock time since Start - useful for live UI while audio
// may still be buffered.
func (r *Recorder) Elapsed() time.Duration { return time.Since(r.start) }

// Options returns the normalized options this recorder runs with
// (exported accessor - cmd/ can't reach the unexported field).
func (r *Recorder) Options() Options { return r.opts }
