package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"fmt"
	"os/signal"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"steno/daemonclient"
)

// App is a THIN VIEW over the stenod daemon: it renders events and forwards
// stop requests. No capture, no engine, no paste — the daemon owns all of
// it. (This also lets the panel build with CGO_ENABLED=0.)
type App struct {
	ctx        context.Context
	target     daemonclient.Target
	device     string
	finalizing atomic.Bool
}

func NewApp(target daemonclient.Target, device string) *App {
	return &App{target: target, device: device}
}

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

func (a *App) notifyError(msg string) {
	_ = exec.Command("notify-send", "-u", "critical", "steno", msg).Start()
}

// run: subscribe to daemon events and render until "final".
func (a *App) run() {
	events, cancel, err := daemonclient.Subscribe()
	if err != nil {
		a.fail("daemon: " + err.Error())
		return
	}
	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSig()

	// SIGINT (toggle second press) = finish: daemon finalizes + pastes.
	go func() {
		<-sigCtx.Done()
		_ = daemonclient.Stop()
	}()

	a.emit("state", map[string]string{"phase": "recording"})
	for ev := range events {
		switch ev["event"] {
		case "live":
			a.emit("live", ev["text"])
		case "elapsed":
			a.emit("elapsed", int(numberOrZero(ev["s"])))
		case "final":
			text, _ := ev["text"].(string)
			pasted, _ := ev["pasted"].(bool)
			errMsg, _ := ev["error"].(string)
			if errMsg != "" {
				a.fail(errMsg + " — transcript: " + text)
				return
			}
			if text == "" {
				a.emit("done", map[string]string{"text": "", "pasted": "false"})
				a.notifyError("nothing heard — recording discarded")
			} else {
				a.emit("done", map[string]string{"text": text, "pasted": fmt.Sprint(pasted)})
			}
			time.Sleep(1200 * time.Millisecond)
			runtime.Quit(a.ctx)
			return
		}
	}
	_ = cancel
}

// Finish forwards the stop request to the daemon (frontend button).
func (a *App) Finish() { _ = daemonclient.Stop() }

func (a *App) fail(msg string) {
	a.emit("done", map[string]string{"text": "", "pasted": "false", "error": msg})
	a.notifyError(msg)
	time.Sleep(2500 * time.Millisecond)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

func numberOrZero(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

var _ = json.Marshal
