package main

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"steno"
	"steno/audio"
	parakeet "steno/engine/parakeet"
	"steno/live"
	"steno/paste"
	"steno/uinput"
)

// Options configure the overlay. Preview mode fakes an entire session so
// the design can be judged with zero recording involved.
type Options struct {
	Preview    bool
	TargetAddr string // destination window address, captured at hotkey press
	Device     string
	ModelPath  string
	Language   string
}

// App is the Wails-bound overlay controller. Real mode: this process owns
// capture + the live engine + final delivery (typed via virtual keyboard).
type App struct {
	ctx      context.Context
	cfg      Options
	quitting atomic.Bool

	mu          sync.Mutex
	eng         *parakeet.Engine
	tx          steno.Transcriber
	stream      *audio.Stream
	sess        *live.Session
	start       time.Time
	finalizing  atomic.Bool
}

func NewApp(opts Options) *App { return &App{cfg: opts} }

// Startup implements wails OnStartup.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx

	if a.cfg.Preview {
		go a.previewSession()
		return
	}
	go a.run()
}

// Shutdown implements wails OnShutdown.
func (a *App) Shutdown(context.Context) {}

func (a *App) emit(event string, payload any) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, event, payload)
	}
}

// Quit closes the overlay.
func (a *App) Quit() {
	a.quitting.Store(true)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

func (a *App) notifyError(msg string) {
	_ = exec.Command("notify-send", "-u", "critical", "steno", msg).Start()
}

// previewSession replays a scripted fake session: loading → recording
// (growing live text + animated waveform) → finalizing → done. Holds at
// done so the design can be inspected; the ✕ button quits.
func (a *App) previewSession() {
	emit := a.emit

	emit("state", map[string]string{"phase": "loading"})
	time.Sleep(700 * time.Millisecond)
	emit("state", map[string]string{"phase": "recording"})

	sentence := []string{"so", "so in", "so in the", "so in the overlay",
		"so in the overlay you", "so in the overlay you should",
		"so in the overlay you should see", "so in the overlay you should see your",
		"so in the overlay you should see your words", "so in the overlay you should see your words appear",
		"so in the overlay you should see your words appear live."}

	confirmed := ""
	for i := range sentence {
		partial := strings.Join(sentence[max(0, i-2):i+1], " ")
		emit("live", map[string]string{"confirmed": confirmed, "partial": partial})
		emit("wave", fakeBars())
		time.Sleep(650 * time.Millisecond)
		if i%3 == 2 {
			confirmed = strings.Join(sentence[:i+1], " ")
			emit("live", map[string]string{"confirmed": confirmed, "partial": ""})
		}
	}
	emit("live", map[string]string{"confirmed": strings.Join(sentence, " "), "partial": ""})

	emit("state", map[string]string{"phase": "finalizing"})
	emit("wave", flatBars())
	time.Sleep(1400 * time.Millisecond)

	emit("state", map[string]string{"phase": "done"})
	emit("final", map[string]any{
		"text":   strings.Join(sentence, " "),
		"pasted": true,
	})
	// Preview holds at the final state for inspection; ✕ quits.
	select {}
}

func fakeBars() []float64 {
	bars := make([]float64, 12)
	for i := range bars {
		bars[i] = rand.Float64()*0.85 + 0.1
	}
	return bars
}

func flatBars() []float64 {
	bars := make([]float64, 12)
	for i := range bars {
		bars[i] = 0.08
	}
	return bars
}

// ── real session ──────────────────────────────────────────────────────────

// run is the real dictation session. ORDER MATTERS: capture starts
// IMMEDIATELY (the first words after the hotkey must be captured), and the
// engine loads in parallel — buffered audio is fed to the live session as
// soon as the model is ready.
func (a *App) run() {
	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSig()

	// 1. CAPTURE FIRST — instant.
	stream, err := audio.StartStream(sigCtx, audio.Options{Device: a.cfg.Device})
	if err != nil {
		a.fail("capture: " + err.Error())
		return
	}
	a.mu.Lock()
	a.stream = stream
	a.mu.Unlock()

	// 2. Focus hand-back (overlay mapped with focus; give it back so
	// keystrokes later land in the destination).
	if a.cfg.TargetAddr != "" {
		if err := paste.FocusWindow(a.cfg.TargetAddr); err != nil {
			a.fail("refocus destination: " + err.Error())
			return
		}
	}

	// 3. Engine loads in parallel with capture.
	a.eng = parakeet.New(a.cfg.ModelPath, a.cfg.Language)
	loaded := make(chan steno.Transcriber, 1)
	loadErr := make(chan error, 1)
	go func() {
		tx, err := a.eng.Load(sigCtx)
		if err != nil {
			loadErr <- err
			return
		}
		loaded <- tx
	}()

	// 4. Feed loop: buffers chunks until the live session exists, then
	// feeds it directly. Never blocks capture.
	var pendingMu sync.Mutex
	var pending [][]byte
	var sess *live.Session
	feedDone := make(chan struct{})
	go func() {
		defer close(feedDone)
		chunk := make([]byte, 8192)
		for {
			n, err := stream.ReadChunk(chunk)
			if n > 0 {
				c := bytes.Clone(chunk[:n])
				pendingMu.Lock()
				if sess != nil {
					sess.Feed(c)
				} else {
					pending = append(pending, c)
				}
				pendingMu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	// 5. Model ready → create the live session, drain buffered audio.
	select {
	case <-loaded:
	case lerr := <-loadErr:
		a.fail("engine: " + lerr.Error())
		return
	}
	liveSess, err := a.eng.StartLive(live.Callbacks{
		OnUpdate: func(snapshot string) { a.emit("live", snapshot) },
	})
	if err != nil {
		a.fail("live: " + err.Error())
		return
	}

	pendingMu.Lock()
	for _, c := range pending {
		liveSess.Feed(c)
	}
	pending = nil
	sess = liveSess
	pendingMu.Unlock()

	a.mu.Lock()
	a.sess = sess
	a.start = time.Now()
	a.mu.Unlock()

	a.emit("state", map[string]string{"phase": "recording"})

	// Timer for UIs.
	go func() {
		t := time.NewTicker(400 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				a.emit("elapsed", int(time.Since(a.start).Seconds()))
			case <-a.ctx.Done():
				return
			}
		}
	}()

	// Recording until: SIGINT (toggle press 2) or overlay window closed.
	<-sigCtx.Done()

	if _, err = stream.Stop(); err != nil {
		a.fail("capture stop: " + err.Error())
		return
	}
	<-feedDone // live session has every byte

	a.finalize(sess.PCM())
}

// finalize: full-accuracy decode of the whole recording, deliver by typing
// into the focused destination (focus was handed back at startup), show
// done, quit.
func (a *App) finalize(pcm []byte) {
	if a.finalizing.CompareAndSwap(false, true) {
		// only the first caller proceeds
	} else {
		return
	}
	a.emit("state", map[string]string{"phase": "finalizing"})
	a.emit("live", "")

	txCtx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	usePcm := a.sess.PCM()
	if len(usePcm) == 0 {
		usePcm = pcm
	}
	result, err := a.tx.Transcribe(txCtx, usePcm, steno.AudioFormat{
		SampleRate: 16000,
		Channels:   1,
	})
	if err != nil {
		a.fail("transcribe: " + err.Error())
		return
	}
	text := strings.TrimSpace(result.Text)
	if text == "" {
		a.emit("done", map[string]string{"text": "", "pasted": "false"})
		a.notifyError("nothing heard — recording discarded")
		time.Sleep(1500 * time.Millisecond)
		runtime.Quit(a.ctx)
		return
	}

	// Deliver by TYPING into the focused window (the destination holds
	// focus — handed back at startup). Clipboard backup first so the
	// transcript is never lost even if typing is interrupted.
	_ = setClipboard(text)
	if err := typeIntoFocus(text); err != nil {
		a.fail("deliver: " + err.Error() + " — transcript is on your clipboard")
		return
	}
	a.emit("done", map[string]string{"text": text, "pasted": "typed"})

	// Let the user read the confirmation, then quit.
	time.Sleep(1200 * time.Millisecond)
	runtime.Quit(a.ctx)
}

// Finish is exposed as a binding for completeness; the real finish gesture
// is the hotkey's second press (SIGINT).
func (a *App) Finish() {
	a.finalize(nil)
}

func (a *App) fail(msg string) {
	a.emit("done", map[string]string{"text": "", "pasted": "false", "error": msg})
	a.notifyError(msg)
	time.Sleep(2500 * time.Millisecond)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// typeIntoFocus opens the virtual keyboard and types text into the window
// that currently has focus (the destination — focus was handed back at
// startup). Fallback: clipboard (wl-copy) so the transcript is never lost.
func typeIntoFocus(text string) error {
	t, err := uinput.Open()
	if err != nil {
		if err := setClipboard(text); err != nil {
			return err
		}
		return errors.New("no virtual keyboard; transcript is on your clipboard")
	}
	defer t.Close()
	return t.Type(text, 0)
}

// setClipboard best-effort copies text (wl-copy on Linux).
func setClipboard(text string) error {
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
