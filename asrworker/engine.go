package asrworker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"

	"steno"
)

// Engine is a steno.Engine that starts the ASR worker subprocess and
// serializes requests over stdin/stdout. If the worker cannot start or
// fails its ready handshake it falls back to the supplied CPU engine.
type Engine struct {
	WorkerPath string
	ModelPath  string
	Device     string // auto | gpu | cpu
	Fallback   steno.Engine

	mu           sync.Mutex
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	reader       *bufio.Reader
	nextID       int
	nextStream   int
	loaded       bool
	usedFallback bool
	fallbackTX   steno.Transcriber
	backend      string
}

// NewEngine builds a worker-backed engine with an in-process CPU fallback.
func NewEngine(workerPath, modelPath, device string, fallback steno.Engine) *Engine {
	if device == "" {
		device = string(BackendAuto)
	}
	return &Engine{WorkerPath: workerPath, ModelPath: modelPath, Device: device, Fallback: fallback}
}

func (e *Engine) Name() string { return "parakeet" }

// Backend reports the worker backend for diagnostics, or empty before Load.
func (e *Engine) Backend() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.backend
}

// Load starts the worker and waits for its ready handshake. Any startup
// failure falls through to the in-process CPU fallback.
func (e *Engine) Load(ctx context.Context) (steno.Transcriber, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.loaded {
		if e.usedFallback {
			return e.fallbackTX, nil
		}
		return e, nil
	}
	if e.WorkerPath != "" {
		if err := e.startLocked(ctx); err == nil {
			e.loaded = true
			return e, nil
		}
		e.killLocked()
	}
	if e.Fallback == nil {
		return nil, errors.New("asrworker: worker unavailable and no CPU fallback configured")
	}
	tx, err := e.Fallback.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("asrworker: worker unavailable; CPU fallback failed: %w", err)
	}
	e.fallbackTX = tx
	e.usedFallback = true
	e.loaded = true
	e.backend = string(BackendCPU)
	return tx, nil
}

func (e *Engine) startLocked(ctx context.Context) error {
	args := []string{"-model", e.ModelPath, "-device", e.Device}
	cmd := exec.Command(e.WorkerPath, args...)
	configureWorkerCmd(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return err
	}
	reader := bufio.NewReader(stdout)
	type readyResult struct {
		ready Ready
		err   error
	}
	ch := make(chan readyResult, 1)
	go func() {
		var r Ready
		line, rerr := reader.ReadBytes('\n')
		if rerr == nil {
			rerr = json.Unmarshal(line, &r)
		}
		ch <- readyResult{ready: r, err: rerr}
	}()
	var res readyResult
	select {
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return ctx.Err()
	case res = <-ch:
	}
	if res.err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return res.err
	}
	if !res.ready.Ready {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if res.ready.Error == "" {
			return errors.New("asrworker: worker failed to start")
		}
		return errors.New(res.ready.Error)
	}
	e.cmd = cmd
	e.stdin = stdin
	e.reader = reader
	e.backend = res.ready.Backend
	return nil
}

func (e *Engine) killLocked() {
	if e.stdin != nil {
		_ = e.stdin.Close()
		e.stdin = nil
	}
	if e.cmd != nil {
		if e.cmd.Process != nil {
			_ = e.cmd.Process.Kill()
		}
		_ = e.cmd.Wait()
		e.cmd = nil
	}
	e.reader = nil
}

// Unload stops the worker and unloads whichever engine is active.
func (e *Engine) Unload() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.usedFallback {
		e.usedFallback = false
		e.fallbackTX = nil
		e.loaded = false
		if e.Fallback != nil {
			return e.Fallback.Unload()
		}
		return nil
	}
	if e.cmd != nil {
		if e.stdin != nil {
			_ = e.stdin.Close()
			e.stdin = nil
		}
		done := make(chan struct{})
		go func() {
			_ = e.cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			if e.cmd.Process != nil {
				_ = e.cmd.Process.Kill()
			}
			<-done
		}
		e.cmd = nil
	}
	e.reader = nil
	e.loaded = false
	return nil
}

func (e *Engine) Loaded() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.loaded
}

// roundTrip sends one request and waits for its matching response. The
// mutex covers stdin/stdout so concurrent streams serialize at the worker.
func (e *Engine) roundTrip(ctx context.Context, req Request) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.loaded || e.cmd == nil || e.stdin == nil {
		return Response{}, errors.New("asrworker: engine not loaded")
	}
	e.nextID++
	req.ID = e.nextID
	data, err := json.Marshal(req)
	if err != nil {
		return Response{}, err
	}
	if _, err := e.stdin.Write(append(data, '\n')); err != nil {
		return Response{}, fmt.Errorf("asrworker: write request: %w", err)
	}
	line, err := e.reader.ReadBytes('\n')
	if err != nil {
		return Response{}, fmt.Errorf("asrworker: read response: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return Response{}, fmt.Errorf("asrworker: decode response: %w", err)
	}
	if resp.ID != req.ID {
		return Response{}, fmt.Errorf("asrworker: response id %d, want %d", resp.ID, req.ID)
	}
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if resp.Error != "" {
		return Response{}, errors.New(resp.Error)
	}
	return resp, nil
}

// Transcribe sends one request to the worker and waits for its response.
func (e *Engine) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	resp, err := e.roundTrip(ctx, Request{
		SampleRate: format.SampleRate,
		Channels:   format.Channels,
		PCM:        pcm,
	})
	if err != nil {
		return steno.Transcript{}, err
	}
	return steno.Transcript{Text: resp.Text, Segments: resp.Segments, Duration: resp.Duration}, nil
}

// NewStream starts a streaming session over the worker protocol.
func (e *Engine) NewStream(ctx context.Context) (steno.StreamSession, error) {
	e.mu.Lock()
	e.nextStream++
	id := e.nextStream
	e.mu.Unlock()
	if _, err := e.roundTrip(ctx, Request{Op: OpStreamBegin, Stream: id}); err != nil {
		return nil, err
	}
	return &workerStream{e: e, id: id}, nil
}

type workerStream struct {
	e      *Engine
	id     int
	mu     sync.Mutex
	closed bool
	final  bool
}

func (s *workerStream) Feed(ctx context.Context, pcm []byte) (steno.StreamSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return steno.StreamSnapshot{}, errors.New("asrworker: stream closed")
	}
	resp, err := s.e.roundTrip(ctx, Request{Op: OpStreamFeed, Stream: s.id, PCM: pcm})
	if err != nil {
		return steno.StreamSnapshot{}, err
	}
	return snapshotFromResponse(resp), nil
}

func (s *workerStream) Finalize(ctx context.Context) (steno.StreamSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return steno.StreamSnapshot{}, errors.New("asrworker: stream closed")
	}
	resp, err := s.e.roundTrip(ctx, Request{Op: OpStreamFinish, Stream: s.id})
	if err != nil {
		return steno.StreamSnapshot{}, err
	}
	s.final = true
	return snapshotFromResponse(resp), nil
}

func (s *workerStream) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.final {
		return
	}
	_, _ = s.e.roundTrip(context.Background(), Request{Op: OpStreamCancel, Stream: s.id})
}

func (s *workerStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if !s.final {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = s.e.roundTrip(ctx, Request{Op: OpStreamCancel, Stream: s.id})
	}
	return nil
}

func snapshotFromResponse(resp Response) steno.StreamSnapshot {
	text := resp.Text
	if text == "" {
		text = resp.Committed + " " + resp.Tentative
	}
	return steno.StreamSnapshot{
		Committed: resp.Committed,
		Tentative: resp.Tentative,
		Text:      text,
		Final:     resp.Final,
	}
}

var (
	_ steno.Engine               = (*Engine)(nil)
	_ steno.Transcriber          = (*Engine)(nil)
	_ steno.StreamingTranscriber = (*Engine)(nil)
)
