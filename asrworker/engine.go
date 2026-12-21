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

// Transcribe sends one request to the worker and waits for its response.
func (e *Engine) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	if err := ctx.Err(); err != nil {
		return steno.Transcript{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.loaded || e.cmd == nil || e.stdin == nil {
		return steno.Transcript{}, errors.New("asrworker: engine not loaded")
	}
	e.nextID++
	req := Request{ID: e.nextID, SampleRate: format.SampleRate, Channels: format.Channels, PCM: pcm}
	data, err := json.Marshal(req)
	if err != nil {
		return steno.Transcript{}, err
	}
	if _, err := e.stdin.Write(append(data, '\n')); err != nil {
		return steno.Transcript{}, fmt.Errorf("asrworker: write request: %w", err)
	}
	line, err := e.reader.ReadBytes('\n')
	if err != nil {
		return steno.Transcript{}, fmt.Errorf("asrworker: read response: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return steno.Transcript{}, fmt.Errorf("asrworker: decode response: %w", err)
	}
	if resp.Error != "" {
		return steno.Transcript{}, errors.New(resp.Error)
	}
	if resp.ID != req.ID {
		return steno.Transcript{}, fmt.Errorf("asrworker: response id %d, want %d", resp.ID, req.ID)
	}
	if err := ctx.Err(); err != nil {
		return steno.Transcript{}, err
	}
	return steno.Transcript{Text: resp.Text, Segments: resp.Segments, Duration: resp.Duration}, nil
}

var (
	_ steno.Engine      = (*Engine)(nil)
	_ steno.Transcriber = (*Engine)(nil)
)
