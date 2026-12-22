// Package asrworker runs ASR in a separate process so the Wails GTK/WebKit
// UI process never loads Vulkan directly, and talks to it over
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

// Request is one worker command. Op empty means one-shot transcription
// (the original protocol); stream_* commands manage an incremental session.
type Request struct {
	ID         int    `json:"id"`
	Op         string `json:"op,omitempty"`
	Stream     int    `json:"stream,omitempty"`
	SampleRate int    `json:"sampleRate"`
	Channels   int    `json:"channels"`
	PCM        []byte `json:"pcm,omitempty"`
}

// Response is one result, error or streaming snapshot.
type Response struct {
	ID        int             `json:"id"`
	Stream    int             `json:"stream,omitempty"`
	Text      string          `json:"text,omitempty"`
	Committed string          `json:"committed,omitempty"`
	Tentative string          `json:"tentative,omitempty"`
	Final     bool            `json:"final,omitempty"`
	Segments  []steno.Segment `json:"segments,omitempty"`
	Duration  time.Duration   `json:"duration,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// Worker operation names.
const (
	OpTranscribe   = ""
	OpStreamBegin  = "stream_begin"
	OpStreamFeed   = "stream_feed"
	OpStreamFinish = "stream_finish"
	OpStreamCancel = "stream_cancel"
)

// Backend names a worker inference backend.
type Backend string

const (
	BackendAuto Backend = "auto"
	BackendGPU  Backend = "gpu"
	BackendCPU  Backend = "cpu"
)

// Server writes Ready once, then serves commands until EOF. One-shot and
// streaming requests are handled in arrival order; streaming keeps per-stream
// state so feed/finalize calls can interleave with other work.
func Server(tx steno.Transcriber, backend string, in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	if err := enc.Encode(Ready{Ready: true, Backend: backend}); err != nil {
		return err
	}
	dec := json.NewDecoder(in)
	streams := map[int]steno.StreamSession{}
	streamer, _ := tx.(steno.StreamingTranscriber)

	for {
		var req Request
		if err := dec.Decode(&req); err != nil {
			if errors.Is(err, io.EOF) {
				for _, s := range streams {
					_ = s.Close()
				}
				return nil
			}
			return err
		}
		resp := Response{ID: req.ID, Stream: req.Stream}
		switch req.Op {
		case OpStreamBegin:
			if streamer == nil {
				resp.Error = "streaming not supported by loaded model"
				break
			}
			sess, err := streamer.NewStream(context.Background())
			if err != nil {
				resp.Error = err.Error()
				break
			}
			streams[req.Stream] = sess
		case OpStreamFeed:
			sess := streams[req.Stream]
			if sess == nil {
				resp.Error = "unknown stream"
				break
			}
			snap, err := sess.Feed(context.Background(), req.PCM)
			fillSnapshot(&resp, snap, err)
		case OpStreamFinish:
			sess := streams[req.Stream]
			if sess == nil {
				resp.Error = "unknown stream"
				break
			}
			snap, err := sess.Finalize(context.Background())
			_ = sess.Close()
			delete(streams, req.Stream)
			resp.Final = true
			fillSnapshot(&resp, snap, err)
		case OpStreamCancel:
			if sess := streams[req.Stream]; sess != nil {
				sess.Cancel()
				_ = sess.Close()
				delete(streams, req.Stream)
			}
		default:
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
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
}

func fillSnapshot(resp *Response, snap steno.StreamSnapshot, err error) {
	if err != nil {
		resp.Error = err.Error()
		return
	}
	resp.Committed = snap.Committed
	resp.Tentative = snap.Tentative
	resp.Text = snap.Text
	resp.Final = resp.Final || snap.Final
}

// WriteReadyError reports a startup failure before exiting. The parent
// treats this as a worker load failure and falls back to CPU in-process.
func WriteReadyError(err error, out io.Writer) {
	_ = json.NewEncoder(out).Encode(Ready{Ready: false, Error: err.Error()})
}
