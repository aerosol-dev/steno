package main

// steno-live Wails shell. The resident controller lives in package
// steno/panel/bar, Wails-free, so the standalone GTK layer-shell bar can
// reuse the same controller without WebKit.

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"steno/hyprland"
	"steno/internal/clipboard"
	"steno/internal/hotkey"
	"steno/panel/bar"
	"steno/paste"
	"steno/platform"
)

// Options configure the overlay.
type Options struct {
	Preview   bool
	Device    string
	ModelPath string
	Language  string
}

// App is the Wails-bound shell around bar.Controller.
type App struct {
	ctx context.Context
	cfg Options
	ui  *wailsUI
	ctl *bar.Controller
}

func NewApp(opts Options) *App { return &App{cfg: opts} }

// Startup implements wails OnStartup. The window starts hidden; the
// controller runs headless until the first dictation command.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	a.ui = &wailsUI{app: a}
	a.ctl = bar.New(bar.Options{
		Preview:   a.cfg.Preview,
		Device:    a.cfg.Device,
		ModelPath: a.cfg.ModelPath,
		Language:  a.cfg.Language,
	}, a.ui)

	// Apply the resident bar's no_focus rule over Hyprland IPC. The
	// standalone GTK layer-shell bar will not need this rule.
	if platform.Detect().Desktop == "Hyprland" {
		ruleCtx, cancelRule := context.WithTimeout(context.Background(), 800*time.Millisecond)
		if err := hotkey.EnsureDictationBarRule(ruleCtx); err != nil {
			liveLog("dictation bar runtime rule failed: %v", err)
		} else {
			liveLog("dictation bar runtime rule applied (no_focus)")
		}
		cancelRule()
	} else {
		liveLog("dictation bar runtime rule skipped (non-Hyprland desktop)")
	}

	if a.cfg.Preview {
		go func() {
			time.Sleep(900 * time.Millisecond) // early WindowShow is dropped by GTK
			runtime.WindowShow(a.ctx)
			time.Sleep(160 * time.Millisecond)
			a.positionTopCenter("")
			a.ctl.Preview()
		}()
		return
	}

	a.ctl.Start()

	// Locate the bar window once for plain-window geometry (X11 fallback;
	// Wayland toplevels cannot be positioned client-side).
	go func() {
		if locateBarWindow() {
			liveLog("bar window located for geometry")
		} else {
			liveLog("bar window not located - geometry fallback unavailable")
		}
		a.positionTopCenter("")
		liveLog("resident ready (hidden, warm)")
	}()
}

// wailsUI implements bar.UI with Wails runtime calls.
type wailsUI struct{ app *App }

func (u *wailsUI) Emit(event string, payload any) {
	if u.app.ctx != nil {
		runtime.EventsEmit(u.app.ctx, event, payload)
	}
}

func (u *wailsUI) Show() {
	if u.app.ctx != nil {
		runtime.WindowShow(u.app.ctx)
	}
}

func (u *wailsUI) Hide() {
	if u.app.ctx != nil {
		runtime.WindowHide(u.app.ctx)
	}
}

func (u *wailsUI) ResizeBar(height int) {
	resizeBarWindow(460, height, barX, barY)
}

func (u *wailsUI) ClipboardGet() (string, error) {
	return runtime.ClipboardGetText(u.app.ctx)
}

func (u *wailsUI) ClipboardSet(text string) error {
	return runtime.ClipboardSetText(u.app.ctx, text)
}

func (u *wailsUI) FocusedWindow() (string, string, error) {
	return paste.FocusedWindow()
}

func (u *wailsUI) FocusWindow(addr string) error {
	return paste.FocusWindow(addr)
}

func (u *wailsUI) NotifyError(msg string) {
	_ = exec.Command("notify-send", "-u", "critical", "steno", msg).Start()
}

func (u *wailsUI) Exit() { gracefulExit() }

// Probe: JS-side diagnostics land in live.log.
func (a *App) Probe(msg string) {
	liveLog("JS: %s", msg)
}

// Quit is the bar close button binding: cancel while busy, otherwise exit.
func (a *App) Quit() {
	if a.ctl != nil {
		a.ctl.Quit()
		return
	}
	gracefulExit()
}

// gracefulExit hands control to Wails' SIGINT handler so GTK shuts down on
// the main thread.
func gracefulExit() {
	liveLog("graceful exit")
	_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	time.Sleep(2 * time.Second)
	os.Exit(0)
}

func (a *App) Shutdown(context.Context) {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	_ = hotkey.ClearDictationBarRule(ctx)
	if a.ctl != nil {
		a.ctl.Shutdown()
		return
	}
	clipboard.Close()
}

func liveLog(format string, args ...any) {
	bar.Logf(format, args...)
}

// positionTopCenter sizes the bar and centers it near the top of the
// monitor the destination window lives on. Geometry comes from Hyprland
// IPC queries; resize is a no-op on Wayland toplevels.
var barX, barY int = 100, 10

func (a *App) positionTopCenter(targetAddr string) {
	const barW, barH, margin = 460, 280, 10
	mon := hyprMonitorFor(targetAddr)
	if mon == nil {
		screens, _ := runtime.ScreenGetAll(a.ctx)
		for _, s := range screens {
			if s.IsCurrent {
				barX, barY = (s.Size.Width-barW)/2, margin
				resizeBarWindow(barW, barH, barX, barY)
				return
			}
		}
		resizeBarWindow(barW, barH, barX, barY)
		return
	}
	barX = mon.X + (mon.Width-barW)/2
	barY = mon.Y + margin
	resizeBarWindow(barW, barH, barX, barY)
}

type hyprMonitor struct {
	X, Y, Width, Height int
}

func hyprMonitorFor(targetAddr string) *hyprMonitor {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := hyprland.New()
	if err != nil {
		return nil
	}
	mons, err := c.Monitors(ctx)
	if err != nil || len(mons) == 0 {
		return nil
	}
	mon := func(m hyprland.Monitor) *hyprMonitor {
		return &hyprMonitor{X: m.X, Y: m.Y, Width: m.Width, Height: m.Height}
	}
	mid := mons[len(mons)/2]
	if targetAddr == "" {
		return mon(mid)
	}
	cls, err := c.Clients(ctx)
	if err != nil {
		return nil
	}
	var target *hyprland.ClientWindow
	for i := range cls {
		if cls[i].Address == targetAddr {
			target = &cls[i]
			break
		}
	}
	if target == nil {
		return mon(mid)
	}
	cx, cy := target.At[0]+target.Size[0]/2, target.At[1]+target.Size[1]/2
	for _, m := range mons {
		if cx >= m.X && cx < m.X+m.Width && cy >= m.Y && cy < m.Y+m.Height {
			return mon(m)
		}
	}
	return nil
}
