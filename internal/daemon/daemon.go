// Package daemon implements the steno resident server: warm engine, unix
// socket control, live dictation sessions with NDJSON event broadcast.
//
// WHY A DAEMON (design rationale): the ASR model takes seconds to load.
// A per-press child pays that cost on every dictation - and a cold Vulkan
// first-init has crashed intermittently. A resident daemon loads once at
// login, keeps the model warm, starts capture in milliseconds, and systemd
// Restart=on-failure self-heals any crash.
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"steno"
	"steno/audio"
	"steno/live"
	"steno/paste"
)

// Target is the paste destination captured at hotkey press time.
type Target struct {
	Class string `json:"class"`
	Addr  string `json:"addr"`
}

func (t Target) empty() bool { return t.Addr == "" }

// LiveStarter is the optional engine capability for live dictation.
type LiveStarter interface {
	StartLive(cbs live.Callbacks) (*live.Session, error)
}

type session struct {
	cancel   context.CancelFunc
	stream   *audio.Stream
	live     *live.Session
	tx       steno.Transcriber
	target   Target
	start    time.Time
	feedDone chan struct{}
}

// Daemon is the resident server core.
type Daemon struct {
	mu     sync.Mutex
	eng    steno.Engine
	sess   *session
	subsMu sync.Mutex
	subs   map[chan []byte]struct{}
	rate   int
}

func New(eng steno.Engine) *Daemon {
	return &Daemon{eng: eng, subs: map[chan []byte]struct{}{}, rate: 16000}
}

// Subscribe registers an event stream channel; the returned func unsubscribes.
func (d *Daemon) Subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 64)
	d.subsMu.Lock()
	d.subs[ch] = struct{}{}
	d.subsMu.Unlock()
	return ch, func() {
		d.subsMu.Lock()
		delete(d.subs, ch)
		d.subsMu.Unlock()
	}
}

func (d *Daemon) broadcast(v any) {
	line, err := json.Marshal(v)
	if err != nil {
		return
	}
	line = append(line, '\n')
	d.subsMu.Lock()
	defer d.subsMu.Unlock()
	for ch := range d.subs {
		select {
		case ch <- line:
		default: // slow subscriber: drop rather than stall the daemon
		}
	}
}

// Recording reports whether a dictation session is live.
func (d *Daemon) Recording() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sess != nil
}

// Start begins a dictation session capturing toward the given target.
// The model must already be warm (daemon loads at boot).
func (d *Daemon) Start(target Target, device string) error {
	d.mu.Lock()
	if d.sess != nil {
		d.mu.Unlock()
		return fmt.Errorf("already recording")
	}
	eng := d.eng
	d.mu.Unlock()
	if eng == nil {
		return fmt.Errorf("engine not loaded")
	}

	var liveStarter LiveStarter
	tx, err := eng.Load(context.Background())
	if err != nil {
		return fmt.Errorf("engine: %w", err)
	}
	if ls, ok := eng.(LiveStarter); ok {
		liveStarter = ls
	}

	ctx, cancel := context.WithCancel(context.Background())
	stream, err := audio.StartStream(ctx, audio.Options{Device: device})
	if err != nil {
		cancel()
		return fmt.Errorf("capture: %w", err)
	}

	s := &session{
		cancel:   cancel,
		stream:   stream,
		tx:       tx,
		target:   target,
		start:    time.Now(),
		feedDone: make(chan struct{}),
	}
	d.mu.Lock()
	d.sess = s
	d.mu.Unlock()

	slog.Info("dictation session started", "target_class", target.Class)
	d.broadcast(map[string]any{"event": "state", "phase": "recording"})

	if liveStarter != nil {
		liveSess, err := liveStarter.StartLive(live.Callbacks{
			OnUpdate: func(snapshot string) {
				d.broadcast(map[string]any{"event": "live", "text": snapshot})
			},
		})
		if err != nil {
			s.live = nil // degrade to batch: stop still final-transcribes
		} else {
			s.live = liveSess
		}
	}

	// Feed loop: capture → live session, until the stream stops.
	go func() {
		defer close(s.feedDone)
		chunk := make([]byte, 8192)
		for {
			n, err := stream.ReadChunk(chunk)
			if n > 0 {
				sessFeed(s, chunk[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	// Elapsed ticker for UIs.
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				d.broadcast(map[string]any{"event": "elapsed", "s": int(time.Since(s.start).Seconds())})
			case <-ctx.Done():
				return
			}
		}
	}()
	return nil
}

// sessFeed is split out so the feed goroutine reads clearly.
func sessFeed(s *session, chunk []byte) {
	if s.live != nil {
		s.live.Feed(chunk)
	}
}

// Stop ends the session: final full-accuracy decode, paste into the target.
// The heavy part runs in a goroutine; progress lands as events.
func (d *Daemon) Stop() {
	d.mu.Lock()
	s := d.sess
	if s == nil {
		d.mu.Unlock()
		return
	}
	d.sess = nil
	d.mu.Unlock()
	slog.Info("dictation session stopping", "duration_s", time.Since(s.start).Seconds())

	go func() {
		pcm, err := s.stream.Stop()
		if err != nil {
			d.broadcast(map[string]any{"event": "final", "error": "capture: " + err.Error()})
			return
		}
		<-s.feedDone

		// Final decode: prefer the live session's full re-decode (its
		// design guarantees accuracy); fall back to the batch transcriber
		// when live mode never engaged.
		final := ""
		if s.live != nil {
			final = s.live.Stop()
		}
		if final == "" {
			txCtx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			result, err := s.tx.Transcribe(txCtx, pcm, steno.AudioFormat{
				SampleRate: d.rate,
				Channels:   1,
			})
			cancel()
			if err == nil {
				final = strings.TrimSpace(result.Text)
			}
		}

		txCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := paste.PasteTo(txCtx, s.target.Class, s.target.Addr, final); err != nil {
			slog.Error("paste failed", "err", err, "text", final)
			d.broadcast(map[string]any{"event": "final", "error": "paste: " + err.Error(), "text": final})
			return
		}
		slog.Info("dictation delivered", "chars", len(final), "target_class", s.target.Class)
		d.broadcast(map[string]any{"event": "final", "text": final, "pasted": true})
		s.cancel()
	}()
}
