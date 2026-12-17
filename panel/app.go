package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"steno"
	"steno/audio"
	parakeet "steno/engine/parakeet"
	"steno/live"
	"steno/livecontrol"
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

	mu         sync.Mutex
	eng        *parakeet.Engine
	tx         steno.Transcriber
	stream     *audio.Stream
	sess       *live.Session
	start      time.Time
	finalizing atomic.Bool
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

// Quit closes the overlay (✕ button).
func (a *App) Quit() {
	a.quitting.Store(true)
	gracefulExit()
}

// gracefulExit ends the process the ONLY safe way in a Wails app: hand
// control to Wails' own SIGINT handler — it shuts GTK down on the main
// thread. Calling runtime.Quit from a background goroutine runs
// gtk_main_quit off-thread (GTK is main-thread-only) and segfaults — that
// was the finish-crash. Call this ONLY after all session work is done.
func gracefulExit() {
	liveLog("graceful exit")
	_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	time.Sleep(2 * time.Second) // Wails shutdown should beat this
	os.Exit(0)
}

func (a *App) notifyError(msg string) {
	_ = exec.Command("notify-send", "-u", "critical", "steno", msg).Start()
}

// liveLog appends a diagnostic line to $XDG_RUNTIME_DIR/steno/live.log.
// The panel's stderr goes nowhere when spawned by the toggle, so the
// pipeline logs its own trail — every failed dictation is diagnosable.
func liveLog(format string, args ...any) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = "/tmp"
	}
	_ = os.MkdirAll(filepath.Join(dir, "steno"), 0o700)
	f, err := os.OpenFile(filepath.Join(dir, "steno", "live.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, time.Now().Format("15:04:05.000")+" "+format+"\n", args...)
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
	// SIGRTMIN+2 is the finish gesture. Not SIGINT/SIGTERM — the Wails
	// runtime hooks those and shuts the process down, racing our finalize.
	// Not SIGUSR1 — WebKit's JavaScriptCore claims it for GC ("Overriding
	// existing handler for signal 10" at startup; firing it crashes GTK).
	// Not SIGRTMIN/SIGRTMIN+1 — glibc reserves those (NPTL cancellation,
	// setxid); os/signal cannot catch them. SIGRTMIN+2 is claimed by
	// nobody else in this process.
	// Go's stdlib syscall has NO SIGRTMIN constant on Linux (glibc computes
	// it at runtime; stdlib can't). glibc reserves 34/35 for NPTL, so the
	// first safe real-time signal is hardcoded 36.
	finishSig := syscall.Signal(36)
	liveLog("finish gesture registered as signal %d", int(finishSig))
	sigCtx, stopSig := signal.NotifyContext(context.Background(), finishSig)
	defer stopSig()

	// Control socket: the toggle's second press sends {"cmd":"finish"}
	// here — environment-independent, no signal-mask games. The direct
	// signal (36) stays registered as a fallback.
	finishCh := make(chan struct{}, 1)
	stopCtl := livecontrol.ListenLive(func(cmd string) {
		if cmd == "finish" {
			select {
			case finishCh <- struct{}{}:
			default:
			}
		}
	})
	defer stopCtl()

	// 1. CAPTURE FIRST — instant.
	liveLog("session start: model=%s device=%q target=%q",
		filepath.Base(a.cfg.ModelPath), a.cfg.Device, a.cfg.TargetAddr)
	stream, err := audio.StartStream(sigCtx, audio.Options{Device: a.cfg.Device})
	if err != nil {
		liveLog("FAIL capture: %v", err)
		a.fail("capture: " + err.Error())
		return
	}
	liveLog("capture started")
	a.mu.Lock()
	a.stream = stream
	a.mu.Unlock()

	// 2. Focus hand-back (overlay mapped with focus; give it back so
	// keystrokes later land in the destination).
	if a.cfg.TargetAddr != "" {
		if err := paste.FocusWindow(a.cfg.TargetAddr); err != nil {
			liveLog("FAIL refocus: %v", err)
			a.fail("refocus destination: " + err.Error())
			return
		}
		liveLog("focus handed to destination")
	}

	// 3. Engine loads in parallel with capture.
	a.eng = parakeet.New(a.cfg.ModelPath, a.cfg.Language)
	loaded := make(chan steno.Transcriber, 1)
	loadErr := make(chan error, 1)
	go func() {
		start := time.Now()
		tx, err := a.eng.Load(sigCtx)
		if err != nil {
			liveLog("FAIL engine load: %v", err)
			loadErr <- err
			return
		}
		liveLog("engine loaded in %v", time.Since(start).Round(time.Millisecond))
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
		OnUpdate: func(snapshot string) {
			liveLog("tick: %q", snapshot)
			a.emit("live", snapshot)
		},
	})
	if err != nil {
		a.fail("live: " + err.Error())
		return
	}

	pendingMu.Lock()
	drained := 0
	for _, c := range pending {
		liveSess.Feed(c)
		drained += len(c)
	}
	pending = nil
	sess = liveSess
	pendingMu.Unlock()
	liveLog("live session ready, drained %d buffered bytes", drained)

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

	// Recording until: control socket finish (toggle press 2, primary) or
	// the direct-signal fallback.
	select {
	case <-finishCh:
	case <-sigCtx.Done():
	}
	liveLog("finish signal, recording lasted %v", time.Since(a.start).Round(time.Millisecond))

	if _, err = stream.Stop(); err != nil {
		liveLog("FAIL capture stop: %v", err)
		a.fail("capture stop: " + err.Error())
		return
	}
	<-feedDone // live session has every byte

	// ONE full-accuracy decode, inside the session: Stop halts the tick
	// loop and WAITS for any in-flight tick before decoding. The model
	// context is never used concurrently — parakeet_full on the same C
	// context races, and that race was the empty-transcript bug.
	text := sess.Stop()
	a.finalize(text)
}

// finalize delivers the final transcript (decoded by sess.Stop): type into
// the focused destination (focus was handed back at startup), show done,
// quit.
func (a *App) finalize(text string) {
	if !a.finalizing.CompareAndSwap(false, true) {
		return
	}
	a.emit("state", map[string]string{"phase": "finalizing"})
	a.emit("live", "")
	liveLog("final transcript: %d chars: %q", len(text), text)
	if text == "" {
		a.emit("done", map[string]string{"text": "", "pasted": "false"})
		a.notifyError("nothing heard — recording discarded")
		time.Sleep(1500 * time.Millisecond)
		gracefulExit()
		return
	}

	// Deliver by TYPING into the focused window (the destination holds
	// focus — handed back at startup). Clipboard backup first so the
	// transcript is never lost even if typing is interrupted.
	_ = setClipboard(text)
	if err := typeIntoFocus(text); err != nil {
		liveLog("FAIL deliver: %v", err)
		a.fail("deliver: " + err.Error() + " — transcript is on your clipboard")
		return
	}
	a.emit("done", map[string]string{"text": text, "pasted": "typed"})
	liveLog("delivered ok")

	// Let the user read the confirmation, then quit.
	time.Sleep(1200 * time.Millisecond)
	gracefulExit()
}

func (a *App) fail(msg string) {
	liveLog("FAIL: %s", msg)
	a.emit("done", map[string]string{"text": "", "pasted": "false", "error": msg})
	a.notifyError(msg)
	time.Sleep(2500 * time.Millisecond)
	gracefulExit()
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
