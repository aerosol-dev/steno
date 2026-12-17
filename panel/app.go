package main

import (
	"context"
	"math/rand"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Options configure the overlay. Preview mode fakes an entire session so
// the design can be judged with zero recording involved.
type Options struct {
	Preview    bool
	TargetAddr string // destination window address, captured at hotkey press

	// Real-mode fields (wired in a later step — kept neutral, no OS types):
	Device   string
	Engine   string // "parakeet" | "whispercpp"
	Model    string
	Language string
}

// App is the Wails-bound overlay controller.
type App struct {
	ctx      context.Context
	preview  bool
	quitting atomic.Bool
}

func NewApp(opts Options) *App { return &App{preview: opts.Preview} }

// Startup implements wails OnStartup.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx

	if a.preview {
		go a.previewSession()
		return
	}
	// Real session wiring lands in a later commit — for now non-preview
	// builds still show the UI in recording state so the design can be
	// reviewed.
	go a.previewSession()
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

// previewSession replays a scripted fake session: loading → recording
// (growing live text + animated waveform) → finalizing → done. Pauses at
// "done" so the design can be inspected, then quits.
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
	// Preview holds at the final state so the design can be inspected;
	// the finish button quits.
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
