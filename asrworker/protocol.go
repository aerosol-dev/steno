// Package asrworker runs Parakeet ASR in a separate process so the Wails
// GTK/WebKit UI process never loads Vulkan directly, and talks to it over
// newline-delimited JSON (PCM is base64 inside JSON).
package asrworker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"steno"
)

// Ready is the handshake line the worker writes after loading its model.
type Ready struct {
	Ready   bool   `json:"ready"`
	Backend string `json:"backend,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Request is one transcription request. PCM is encoded as base64 by JSON.
type Request struct {
	ID         int    `json:"id"`
	SampleRate int    `json:"sampleRate"`
	Channels   int    `json:"channels"`
	PCM        []byte `json:"pcm"`
}

// Response is one transcription result or error.
type Response struct {
	ID       int             `json:"id"`
	Text     string          `json:"text,omitempty"`
	Segments []steno.Segment `json:"segments,omitempty"`
	Duration time.Duration   `json:"duration,omitempty"`
	Error    string          `json:"error,omitempty"`
}

// Backend names a worker inference backend.
type Backend string

const (
	BackendAuto Backend = "auto"
	BackendGPU  Backend = "gpu"
	BackendCPU  Backend = "cpu"
)

// Server writes Ready once, then serves transcription requests until EOF.
// A single transcriber is used sequentially; requests are processed in
// order, matching Parakeet's stateful context contract.
func Server(tx steno.Transcriber, backend string, in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	if err := enc.Encode(Ready{Ready: true, Backend: backend}); err != nil {
		return err
	}
	dec := json.NewDecoder(in)
	for {
		var req Request
		if err := dec.Decode(&req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		resp := Response{ID: req.ID}
		if tx == nil {
			resp.Error = "transcriber not loaded"
		} else {
			tr, err := tx.Transcribe(context.Background(), req.PCM, steno.AudioFormat{SampleRate: req.SampleRate, Channels: req.Channels})
			if err != nil {
				resp.Error = err.Error()
			} else {
				resp.Text = tr.Text
				resp.Segments = tr.Segments
				resp.Duration = tr.Duration
			}
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
}

// WriteReadyError reports a startup failure before exiting. The parent
// treats this as a worker load failure and falls back to CPU in-process.
func WriteReadyError(err error, out io.Writer) {
	_ = json.NewEncoder(out).Encode(Ready{Ready: false, Error: err.Error()})
}
