package main

import (
	"context"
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
	whispercpp "steno/engine/whispercpp"
	"steno/live"
	"steno/paste"
)

// AppConfig is everything the toggle parent figured out before spawning us.
type AppConfig struct {
	TargetAddr  string
	TargetClass string
	Device      string
	ModelPath   string
	Language    string
	EngineName  string // "parakeet" | "whispercpp"
}

// App is the Wails-bound overlay application.
type App struct {
	ctx context.Context
	cfg AppConfig

	mu         sync.Mutex
	eng        steno.Engine
	tx         steno.Transcriber
	stream     *audio.Stream
	sess       *live.Session
	start      time.Time
	finalizing atomic.Bool
}

func NewApp(cfg AppConfig) *App { return &App{cfg: cfg} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.emit("state", map[string]string{"phase": "loading"})
	go a.run()
}

func (a *App) shutdown(context.Context) {}

func (a *App) emit(event string, payload any) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, event, payload)
	}
}

// notifyError surfaces errors via the desktop notification daemon — a
// detached overlay has no stderr worth reading.
func (a *App) notifyError(msg string) {
	_ = exec.Command("notify-send", "-u", "critical", "steno", msg).Start()
}

// run does the whole session: load engine → capture → live ticks. It
// finishes when Finish() is called (frontend button or the toggle's SIGINT).
func (a *App) run() {
	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSig()
	go func() {
		<-sigCtx.Done()
		a.Finish()
	}()

	switch a.cfg.EngineName {
	case "whispercpp":
		a.eng = whispercpp.New(a.cfg.ModelPath, a.cfg.Language)
	default:
		a.eng = parakeet.New(a.cfg.ModelPath, a.cfg.Language)
	}
	tx, err := a.eng.Load(sigCtx)
	if err != nil {
		a.fail("engine: " + err.Error())
		return
	}
	a.mu.Lock()
	a.tx = tx
	a.mu.Unlock()

	stream, err := audio.StartStream(sigCtx, audio.Options{Device: a.cfg.Device})
	if err != nil {
		a.fail("capture: " + err.Error())
		return
	}
	a.mu.Lock()
	a.stream = stream
	a.mu.Unlock()

	// Capability interface: live streaming is engine-optional.
	liveEng, ok := a.eng.(interface {
		StartLive(live.Callbacks) (*live.Session, error)
	})
	if !ok {
		a.fail("engine does not support live dictation")
		return
	}
	sess, err := liveEng.StartLive(live.Callbacks{
		OnUpdate: func(snapshot string) { a.emit("live", snapshot) },
	})
	if err != nil {
		a.fail(err.Error())
		return
	}
	a.mu.Lock()
	a.sess = sess
	a.mu.Unlock()

	a.start = time.Now()

	// Hand focus BACK to the destination window: the overlay maps with
	// focus (GTK), which breaks paste delivery later (send_shortcut is a
	// filter on the focused window) and steals keystrokes while dictating.
	if a.cfg.TargetAddr != "" {
		if err := paste.FocusWindow(a.cfg.TargetAddr); err != nil {
			a.fail("refocus destination: " + err.Error())
			return
		}
	}

	a.emit("state", map[string]string{"phase": "recording"})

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

	feedDone := make(chan struct{})
	go func() {
		defer close(feedDone)
		chunk := make([]byte, 8192)
		for {
			n, err := stream.ReadChunk(chunk)
			if n > 0 {
				sess.Feed(chunk[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	<-feedDone

	a.finalize()
}

// Finish stops recording and delivers the transcript (frontend button or
// the toggle's SIGINT).
func (a *App) Finish() { go a.finalize() }

// finalize: graceful capture stop → final full-accuracy decode → paste into
// the captured target → brief "done" display → quit.
func (a *App) finalize() {
	if !a.finalizing.CompareAndSwap(false, true) {
		return
	}
	a.emit("state", map[string]string{"phase": "finalizing"})
	a.emit("live", "")

	a.mu.Lock()
	stream := a.stream
	tx := a.tx
	a.mu.Unlock()
	if stream == nil || tx == nil {
		a.fail("not started")
		return
	}

	pcm, err := stream.Stop()
	if err != nil {
		a.fail("capture stop: " + err.Error())
		return
	}

	// The final decode gets its own generous lifetime — it must not inherit
	// the (already-cancelled) recording context.
	txCtx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	usePcm := a.sess.PCM()
	if len(usePcm) == 0 {
		usePcm = pcm
	}

	// Final decode: the SAME loaded engine that produced the live preview
	// (warm model — no reload, no subprocess). With parakeet this is ~90ms.
	result, err := tx.Transcribe(txCtx, usePcm, steno.AudioFormat{
		SampleRate: stream.Options().SampleRate,
		Channels:   stream.Options().Channels,
	})
	if err != nil {
		a.fail("transcribe: " + err.Error())
		return
	}
	text := result.Text
	text = strings.TrimSpace(text)
	if text == "" {
		a.emit("done", map[string]string{"text": "", "pasted": "false"})
		a.notifyError("nothing heard — recording discarded")
		time.Sleep(1500 * time.Millisecond)
		runtime.Quit(a.ctx)
		return
	}

	if err := paste.PasteTo(txCtx, a.cfg.TargetClass, a.cfg.TargetAddr, text); err != nil {
		a.fail("paste: " + err.Error() + " — transcript: " + text)
		return
	}
	a.emit("done", map[string]string{"text": text, "pasted": "true"})

	// Let the user read the confirmation, then quit.
	time.Sleep(1200 * time.Millisecond)
	runtime.Quit(a.ctx)
}

func (a *App) fail(msg string) {
	a.emit("done", map[string]string{"text": "", "pasted": "false", "error": msg})
	a.notifyError(msg)
	time.Sleep(2500 * time.Millisecond)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}
