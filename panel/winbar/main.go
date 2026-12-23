//go:build windows

// steno-live is the resident dictation bar on Windows. It is a frameless
// opaque Wails window driven by the shared Wails-free panel/bar Controller.
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	winoptions "github.com/wailsapp/wails/v2/pkg/options/windows"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"steno/config"
	"steno/internal/clipboard"
	"steno/notify"
	"steno/panel/bar"
)

//go:embed all:frontend/dist
var assets embed.FS

const (
	barWidth     = 460
	barMinHeight = 54
	barMaxHeight = 280
	barTopMargin = 100
)

// App is exported so Wails exposes its methods at window.go.main.App.
type App struct {
	ctx     context.Context
	ctl     *bar.Controller
	ui      *winUI
	preview bool
}

type winUI struct {
	app *App
	mu  sync.Mutex

	exiting  bool
	shown    bool
	posSet   bool
	width    int
	height   int
	hwnd     uintptr
	pollStop chan struct{}
}

func main() {
	preview := flag.Bool("preview", false, "replay a scripted session for design review")
	device := flag.String("device", "", "capture target (empty = default mic)")
	model := flag.String("model", "", "parakeet model path override")
	language := flag.String("language", "", "transcription language override")
	flag.Parse()

	ui := &winUI{width: barWidth, height: barMinHeight}
	app := &App{ui: ui, preview: *preview}
	ui.app = app
	app.ctl = bar.New(bar.Options{
		Preview:   *preview,
		Device:    *device,
		ModelPath: *model,
		Language:  *language,
	}, ui)
	err := wails.Run(&options.App{
		Title:            "steno-live",
		Width:            barWidth,
		Height:           barMinHeight,
		Frameless:        true,
		AlwaysOnTop:      true,
		StartHidden:      true,
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		Windows: &winoptions.Options{
			WindowClassName: "stenoLiveBar",
			Theme:           winoptions.Dark,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		Bind:       []interface{}{app},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.ui.prepareWindow()
	theme := config.ThemeSystem
	if cfg, err := config.Load(""); err == nil && cfg.UI.Theme != "" {
		theme = cfg.UI.Theme
	}
	a.ui.SetTheme(theme)
	a.ctl.Start()
	if a.preview {
		go func() {
			time.Sleep(900 * time.Millisecond)
			a.ui.Show()
			time.Sleep(160 * time.Millisecond)
			a.ctl.Preview()
		}()
	}
}

func (a *App) shutdown(context.Context) {
	a.ui.stopPositionPoll()
	a.ctl.Shutdown()
}

// SavePosition persists the current bar top-left position after a drag and
// keeps the bar inside the monitor work area.
func (a *App) SavePosition() {
	if a.ctx == nil {
		return
	}
	x, y := wailsruntime.WindowGetPosition(a.ctx)
	if a.ui != nil {
		if cx, cy := a.ui.clampPosition(x, y); cx != x || cy != y {
			wailsruntime.WindowSetPosition(a.ctx, cx, cy)
			x, y = cx, cy
		}
	}
	if err := bar.SavePosition(bar.Position{X: x, Y: y}); err != nil {
		bar.Logf("bar position save failed: %v", err)
	}
}

// ResizeWindow changes the bar height and keeps the top-left anchor.
func (a *App) ResizeWindow(height int) {
	if height < barMinHeight {
		height = barMinHeight
	}
	if height > barMaxHeight {
		height = barMaxHeight
	}
	a.ui.mu.Lock()
	changed := height != a.ui.height
	a.ui.height = height
	a.ui.mu.Unlock()
	if changed && a.ctx != nil {
		wailsruntime.WindowSetSize(a.ctx, barWidth, height)
	}
}

// CloseBar is the frontend close button: cancel a session or hide the bar.
// The resident process and hotkey stay active.
func (a *App) CloseBar() {
	bar.Logf("close button clicked")
	a.ctl.Quit()
}

func (u *winUI) Emit(event string, payload any) {
	if u.app == nil || u.app.ctx == nil {
		return
	}
	switch event {
	case "live":
		if m, ok := payload.(map[string]string); ok {
			payload = map[string]string{
				"confirmed": m["confirmed"],
				"partial":   m["partial"],
			}
		}
	case "state":
		if m, ok := payload.(map[string]string); ok {
			payload = m["phase"]
		}
	case "done":
		if m, ok := payload.(map[string]string); ok {
			payload = map[string]string{
				"text":   m["text"],
				"pasted": m["pasted"],
				"error":  m["error"],
			}
		}
	}
	wailsruntime.EventsEmit(u.app.ctx, "bar", map[string]any{
		"event":   event,
		"payload": payload,
	})
}

func (u *winUI) Show() {
	if u.app == nil || u.app.ctx == nil {
		return
	}
	u.ensurePosition()
	if u.findWindow() != 0 {
		u.showNoActivate()
	} else {
		wailsruntime.WindowShow(u.app.ctx)
	}
	u.mu.Lock()
	u.shown = true
	u.mu.Unlock()
	u.startPositionPoll()
}

func (u *winUI) Hide() {
	if u.app == nil || u.app.ctx == nil {
		return
	}
	u.stopPositionPoll()
	wailsruntime.WindowHide(u.app.ctx)
	u.mu.Lock()
	u.shown = false
	u.mu.Unlock()
}

// ResizeBar is the controller resize command. Growth is driven by the
// frontend transcript layout, so this keeps the minimum height.
func (u *winUI) ResizeBar(height int) {
	if height < barMinHeight {
		height = barMinHeight
	}
	u.app.ResizeWindow(height)
}

func (u *winUI) ClipboardGet() (string, error)  { return clipboard.GetClipboardText() }
func (u *winUI) ClipboardSet(text string) error { return clipboard.SetClipboardText(text) }

func (u *winUI) FocusedWindow() (string, string, error) {
	return clipboard.FocusedWindow()
}

func (u *winUI) FocusWindow(addr string) error {
	return clipboard.FocusWindow(addr)
}

func (u *winUI) NotifyError(msg string) {
	bar.Logf("notify: %s", msg)
	go func() {
		n, err := notify.Send(notify.Options{Title: "steno", Body: msg})
		if err != nil {
			return
		}
		time.Sleep(3 * time.Second)
		_ = n.Close()
	}()
}

func (u *winUI) ResetBarPosition() {
	if u.app == nil || u.app.ctx == nil {
		return
	}
	_ = bar.ResetPositionFile()
	u.posSet = false
	x, y := defaultBarPosition()
	wailsruntime.WindowSetPosition(u.app.ctx, x, y)
	u.mu.Lock()
	u.posSet = true
	u.mu.Unlock()
}

func (u *winUI) Exit() {
	u.mu.Lock()
	if u.exiting {
		u.mu.Unlock()
		return
	}
	u.exiting = true
	u.mu.Unlock()
	if u.app != nil && u.app.ctx != nil {
		go wailsruntime.Quit(u.app.ctx)
		return
	}
	os.Exit(0)
}
