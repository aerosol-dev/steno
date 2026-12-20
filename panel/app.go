package main

// steno-live, resident mode: ONE process, started with the session like
// any other app (exec-once / systemd user service). Between dictations it
// is hidden and idle - model warm, control socket up, zero window. The
// hotkey toggle talks to it over $XDG_RUNTIME_DIR/steno/live.sock:
//   start(target) → show window, hand focus back, capture-first, live ticks
//   finish        → stop capture, one full decode, type into destination
//   cancel        → discard, hide
// Signals (36) stay registered as a fallback finish path only.

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"steno"
	"steno/audio"
	"steno/config"
	"steno/history"
	"steno/hyprland"
	"steno/internal/clipboard"
	"steno/internal/engines"
	"steno/internal/hotkey"
	"steno/internal/record"
	"steno/live"
	"steno/livecontrol"
	"steno/llm"
	"steno/model"
	"steno/secrets"
	"steno/store"
)

// Options configure the overlay. Preview mode fakes a session for design
// review; resident mode is the normal path.
type Options struct {
	Preview   bool
	Device    string
	ModelPath string
	Language  string
}

// graceDuration: pause between the finish signal and the paste chord.
// The finish hotkey may still be physically held when the chord fires,
// a synthetic chord under held SUPER+SHIFT once fired compositor binds
// per keystroke (logged the user out). Config delivery.grace_ms (default
// 200ms), STENO_GRACE_MS env still wins for live tuning. Read per
// delivery so dashboard changes apply without restarting the bar.
func graceDuration() time.Duration {
	if v := os.Getenv("STENO_GRACE_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms >= 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	if cfg, err := config.Load(""); err == nil && cfg.Delivery.GraceMS >= 0 {
		return time.Duration(cfg.Delivery.GraceMS) * time.Millisecond
	}
	return 200 * time.Millisecond
}

// vadSensitivity reads the VAD threshold multiplier from config (per
// session so dashboard changes apply on the next dictation).
func vadSensitivity() float64 {
	if cfg, err := config.Load(""); err == nil && cfg.Asr.VadSensitivity > 0 {
		return cfg.Asr.VadSensitivity
	}
	return 2.2
}

type phase string

const (
	phaseIdle      phase = "idle" // hidden
	phaseLoading   phase = "loading"
	phaseRecording phase = "recording"
	phaseFinishing phase = "finishing" // final decode running
	phaseCleaning  phase = "cleaning"  // LLM cleanup running
	phaseDone      phase = "done"
)

// App is the Wails-bound overlay controller. One process, many sessions.
type App struct {
	ctx        context.Context
	cfg        Options
	finalizing atomic.Bool

	mu    sync.Mutex // guards busy/phase/tx/eng + session handles below
	busy  bool
	phase phase
	eng   steno.Engine
	tx    steno.Transcriber

	stream *audio.Stream
	sess   *live.Session
	start  time.Time

	finishCh chan struct{}
	cancelCh chan struct{}
}

func NewApp(opts Options) *App { return &App{cfg: opts} }

// Startup implements wails OnStartup. The window starts HIDDEN (main.go
// sets StartHidden); everything below runs headless until the first
// `start` command.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	a.phase = phaseIdle
	a.finishCh = make(chan struct{}, 1)
	a.cancelCh = make(chan struct{}, 4)

	// Apply the resident bar's no_focus rule over Hyprland IPC so it also
	// works inside Flatpak, where the host config is not writable. The
	// static installer rule remains for dev/host installs.
	ruleCtx, cancelRule := context.WithTimeout(context.Background(), 800*time.Millisecond)
	if err := hotkey.EnsureDictationBarRule(ruleCtx); err != nil {
		liveLog("dictation bar runtime rule failed: %v", err)
	} else {
		liveLog("dictation bar runtime rule applied (no_focus)")
	}
	cancelRule()

	// Config supplies the resident defaults (parakeet model path,
	// language). Explicit -model/-language flags override. A broken config
	// must not keep the bar from coming up warm.
	cfg, cfgErr := config.Load("")
	if cfgErr != nil {
		liveLog("config load failed (using defaults): %v", cfgErr)
		cfg = config.Defaults()
	}
	if a.cfg.ModelPath == "" {
		a.cfg.ModelPath = cfg.Asr.ParakeetModelPath
		if a.cfg.ModelPath == "" {
			a.cfg.ModelPath = config.DefaultParakeetModelPath()
		}
	}
	if a.cfg.Language == "" {
		a.cfg.Language = cfg.Language
	}
	// Configured data-dir path first, then bundled locations (/app/share
	// in Flatpak, ../share next to the binary, /usr/share).
	a.cfg.ModelPath = model.Resolve(a.cfg.ModelPath)
	liveLog("model: %s", a.cfg.ModelPath)

	if a.cfg.Preview {
		go func() {
			time.Sleep(900 * time.Millisecond) // early WindowShow is dropped by GTK
			runtime.WindowShow(a.ctx)
			time.Sleep(160 * time.Millisecond)
			a.positionTopCenter("")
			a.previewSession()
		}()
		return
	}

	// Finish-gesture fallback: direct signal 36 (see livecontrol for why
	// the socket is primary and this is belt-and-braces).
	sigCtx, stopSig := signal.NotifyContext(context.Background(), syscall.Signal(36))
	defer stopSig()
	go func() {
		<-sigCtx.Done()
		liveLog("finish via direct signal")
		a.signalFinish()
	}()

	// Warm the model NOW - session start latency drops to the engine's
	// init cost (~0.2s cold), not a 670MB model load.
	go a.preloadEngine()

	// HOTKEY ROUTING (grill amendment): the compositor bind execs
	// `steno record` → SendToggle → this socket. The GlobalShortcuts
	// portal client (internal/hotkey) registers fine on Hyprland, but
	// Hyprland-Lua 0.57.2 exposes NO `global` dispatcher, so a keypress
	// can never reach the session - the portal path is dormant until the
	// fork grows dsp.global. Flip STENO_PORTAL_HOTKEY=1 to try it.
	if os.Getenv("STENO_PORTAL_HOTKEY") == "1" {
		go func() {
			_, err := hotkey.RegisterToggle("steno-dictation",
				"Toggle steno dictation", "SUPER+SHIFT+D", a.toggle)
			if err != nil {
				liveLog("portal hotkey unavailable: %v", err)
				return
			}
			liveLog("portal hotkey registered (SUPER+SHIFT+D)")
		}()
	}

	// PERSISTENT BAR: visible whenever steno runs (grill decision) - the
	// pill sits on screen idle, unfolds during dictation, collapses back.
	// Sequence: convert the (created, unmapped) window to a Wayland layer
	// surface FIRST (layer-shell is client-sized → growth works; plain
	// windows can neither move nor resize on Wayland), then show.
	go func() {
		if !isWayland() {
			liveLog("X11 session - plain window (geometry works there)")
			layerActive = false
		} else if initLayerShell() {
			// Single attempt: wails has already realized the window by
			// OnStartup, so layer-shell init can't apply - retrying was a
			// 5s boot delay before the bar first appeared. (Layer shell
			// needs pre-realize init: phase-2 standalone GTK overlay.)
			layerActive = true
			liveLog("layer shell active (overlay, keyboard none)")
		} else {
			liveLog("layer shell unavailable - plain window")
		}
		a.positionTopCenter("") // plain-window fallback; layer surfaces self-anchor
		// Hidden and warm: the bar window only appears when a dictation
		// session starts (the steno app opens and warms this resident, the
		// hotkey then shows the bar).
		liveLog("resident ready (hidden, warm)")
	}()

	// Register as THE recording child (press 2 looks this pid up to
	// signal the fallback finish path).
	if err := record.WriteLock(os.Getpid()); err != nil {
		liveLog("lock write failed: %v", err)
	}

	// Control socket: serves until process exit. Losing the socket race
	// means another resident overlay is already running - this duplicate
	// exits instead of stealing its socket.
	go func() {
		stop, owner := livecontrol.ListenLive(a.handleCommand)
		if !owner {
			liveLog("another resident overlay owns %s - exiting", livecontrol.LiveSocketPath())
			gracefulExit()
			return
		}
		liveLog("resident overlay up, serving %s", livecontrol.LiveSocketPath())
		_ = stop // socket lives as long as the process
		select {}
	}()
}

func (a *App) buildEngine() (steno.Engine, error) {
	cfg, err := config.Load("")
	if err != nil {
		cfg = config.Defaults()
	}
	cfg.Asr.ParakeetModelPath = a.cfg.ModelPath
	cfg.Language = a.cfg.Language
	return engines.BuildDictationASR(cfg)
}

// preloadEngine loads the model once; sessions reuse it.
func (a *App) preloadEngine() {
	eng, err := a.buildEngine()
	if err != nil {
		liveLog("engine build failed (sessions will retry): %v", err)
		return
	}
	a.mu.Lock()
	a.eng = eng
	a.mu.Unlock()
	tx, err := eng.Load(context.Background())
	if err != nil {
		liveLog("engine preload failed (sessions will retry): %v", err)
		return
	}
	a.mu.Lock()
	a.tx = tx
	a.mu.Unlock()
	liveLog("engine preloaded, idle and hidden")
}

// handleCommand dispatches socket commands. Runs on socket goroutines,
// only channel sends and state flips here; GTK happens in session/goroutines
// via wails runtime calls, which dispatch to the main thread themselves.
func (a *App) handleCommand(c livecontrol.Cmd) map[string]any {
	switch c.Cmd {
	case "start":
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if busy {
			return map[string]any{"ok": false, "error": "already recording"}
		}
		go a.startSession(c.Target, c.Device)
		return nil
	case "finish":
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if !busy {
			return map[string]any{"ok": false, "error": "not recording"}
		}
		a.signalFinish()
		return nil
	case "toggle":
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		if busy {
			a.signalFinish()
		} else {
			go a.startSession("", "")
		}
		return nil
	case "cancel":
		select {
		case a.cancelCh <- struct{}{}:
		default:
		}
		return nil
	case "resize":
		// diagnostics only - the UI has a fixed expanded size
		h := c.H
		if h < 54 {
			h = 54
		}
		layerResize(460, h, barX, barY)
		return nil
	case "status":
		a.mu.Lock()
		defer a.mu.Unlock()
		return map[string]any{"busy": a.busy, "phase": string(a.phase)}
	case "quit":
		gracefulExit()
		return nil
	}
	return map[string]any{"ok": false, "error": "unknown command " + c.Cmd}
}

// toggle: the ONE hotkey semantic - idle starts, recording finishes.
func (a *App) toggle() {
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	if busy {
		a.signalFinish()
		return
	}
	go a.startSession("", "")
}

func (a *App) signalFinish() {
	select {
	case a.finishCh <- struct{}{}:
	default:
	}
}

// setPhase records state and pushes it to the UI.
func (a *App) setPhase(p phase) {
	a.mu.Lock()
	a.phase = p
	a.mu.Unlock()
	a.emit("state", map[string]string{"phase": string(p)})
}

// startSession runs one full dictation lifecycle on its own goroutine.
// ORDER MATTERS inside: capture starts IMMEDIATELY (the first words after
// the hotkey must be captured); the model is already warm from preload.
func (a *App) startSession(target, device string) {
	t0 := time.Now() // latency instrumentation (live.log timings below)
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return
	}
	a.busy = true
	// drain stale signals from any previous session
	select {
	case <-a.finishCh:
	default:
	}
	a.mu.Unlock()

	// SNAPPY START: capture begins immediately (the first words after the
	// hotkey must be caught), then the bar is shown. The window was
	// positioned once at startup (positionTopCenter) so showing it does
	// not run an IPC query on the hot path. phaseLoading only appears in the
	// rare cold-engine fallback below.

	// Warm transcriber, or load inline if the preload failed.
	a.mu.Lock()
	tx := a.tx
	a.mu.Unlock()
	if tx == nil {
		liveLog("preloaded engine missing - loading inline")
		a.setPhase(phaseLoading)
		a.mu.Lock()
		eng := a.eng
		a.mu.Unlock()
		if eng == nil {
			built, berr := a.buildEngine()
			if berr != nil {
				a.fail("engine: " + berr.Error())
				return
			}
			eng = built
			a.mu.Lock()
			a.eng = eng
			a.mu.Unlock()
		}
		loaded, err := eng.Load(context.Background())
		if err != nil {
			a.fail("engine: " + err.Error())
			return
		}
		a.mu.Lock()
		a.tx = loaded
		a.mu.Unlock()
		tx = loaded
	}

	// 1. CAPTURE FIRST - instant.
	device2 := device
	if device2 == "" {
		device2 = a.cfg.Device
	}
	stream, err := audio.StartStream(context.Background(), audio.Options{Device: device2})
	if err != nil {
		liveLog("FAIL capture: %v", err)
		a.fail("capture: " + err.Error())
		return
	}

	// Show the bar now that capture is live. The window was already
	// positioned at startup; hide again in endSession when idle. The
	// Hyprland no_focus rule keeps the destination focused; the snapshot
	// and delayed restore are a fallback for compositors that ignore it.
	if a.ctx != nil {
		active := a.logFocusedWindow("before show")
		showTarget := captureFocusTarget(target, active)
		runtime.WindowShow(a.ctx)
		a.logFocusedWindow("after show")
		if showTarget.Address != "" {
			go a.restoreStolenFocus(showTarget)
		}
	}
	liveLog("capture started, target=%q (+%v)", target, time.Since(t0).Round(time.Millisecond))
	// 3. Live session over the warm transcriber; feed loop buffers chunks
	// until the session exists so not a byte is lost.
	var pendingMu sync.Mutex
	var pending [][]byte
	var sess *live.Session
	var fedBytes atomic.Int64
	feedDone := make(chan struct{})

	// REAL levels: RMS of each chunk → "level" events (~25Hz) so the UI
	// visualizer moves with your actual voice, not a placeholder animation.
	go func() {
		defer close(feedDone)
		chunk := make([]byte, 8192)
		var lastLevel time.Time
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
				fedBytes.Add(int64(n))
				if now := time.Now(); now.Sub(lastLevel) >= 40*time.Millisecond {
					lastLevel = now
					a.emit("level", rmsLevel(chunk[:n]))
				}
			}
			if err != nil {
				return
			}
		}
	}()
	// Build the live session directly over the warm transcriber.
	var firstTick atomic.Bool // log the first preview latency once
	tickLog := os.Getenv("STENO_TICK_LOG") != "0"
	liveSess, err := live.Start(tx, 16000, live.Callbacks{
		FloorMult: vadSensitivity(),
		OnUpdate: func(snapshot string) {
			if firstTick.CompareAndSwap(false, true) {
				liveLog("first live update at +%v: %q", time.Since(t0).Round(time.Millisecond), snapshot)
			} else if tickLog {
				liveLog("tick +%v: %q", time.Since(t0).Round(time.Millisecond), snapshot)
			}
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

	a.mu.Lock()
	a.sess = sess
	a.stream = stream
	a.start = time.Now()
	startedAt := a.start
	a.mu.Unlock()
	a.setPhase(phaseRecording)
	liveLog("live session ready, drained %d buffered bytes (+%v)", drained, time.Since(t0).Round(time.Millisecond))

	// Elapsed timer for the UI.
	go func() {
		t := time.NewTicker(400 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			a.mu.Lock()
			busy := a.busy && a.phase == phaseRecording
			st := a.start
			a.mu.Unlock()
			if !busy {
				return
			}
			a.emit("elapsed", int(time.Since(st).Seconds()))
		}
	}()

	// Recording until: control-socket finish/cancel (primary) or the
	// direct-signal fallback.
	var cancelled bool
	select {
	case <-a.finishCh:
	case <-a.cancelCh:
		cancelled = true
	}

	if cancelled {
		liveLog("cancelled - discarding")
		_, _ = stream.Stop()
		a.endSession()
		return
	}
	// Tell the UI right away that finishing started: the final decode and
	// optional LLM cleanup take a while, and the label should show what is
	// happening while the last preview text stays on screen.
	a.setPhase(phaseFinishing)
	duration := time.Since(startedAt)
	liveLog("finish signal, recording lasted %v, %d bytes fed", duration.Round(time.Millisecond), fedBytes.Load())

	if _, err = stream.Stop(); err != nil {
		a.fail("capture stop: " + err.Error())
		return
	}
	<-feedDone

	// Diagnostic dump (opt-in via STENO_SAVE_AUDIO=1): write the session
	// audio as a wav into the runtime dir so we can inspect what the
	// model actually heard when hunting hallucinations.
	if os.Getenv("STENO_SAVE_AUDIO") != "" {
		saveDiagnosticAudio(sess.PCM())
	}

	// ONE full-accuracy decode, inside the session: Stop halts the tick
	// loop and WAITS for any in-flight tick before decoding. The model
	// context is never used concurrently.
	text := sess.Stop()
	a.finalText(text, startedAt, duration)
}

// finalText delivers the transcript (type into the focused destination,
// clipboard backup), shows done, hides the bar, returns to idle.
func (a *App) finalText(text string, startedAt time.Time, duration time.Duration) {
	if !a.finalizing.CompareAndSwap(false, true) {
		return
	}
	defer a.finalizing.Store(false)

	text = strings.TrimSpace(text)
	liveLog("final transcript: %d chars: %q", len(text), text)
	if text == "" {
		a.notifyError("nothing heard - recording discarded")
		time.Sleep(900 * time.Millisecond)
		a.endSession()
		return
	}

	// Show the complete raw final transcript in the bar before cleanup
	// (the live ticks may have missed trailing words when finish was hit).
	a.emit("live", text)
	rawText := text

	// OPTIONAL LLM CLEANUP (config: cleanup.enabled + llm profile assignment,
	// BYOK - key from keyring or profile key_env). Removes filler words,
	// fixes punctuation with sentence context. On any failure the raw
	// transcript is delivered unchanged. The UI says "cleaning up" while
	// the network call runs.
	if cleanupEnabled() {
		a.setPhase(phaseCleaning)
	}
	if cleaned, err := a.cleanupText(text); err != nil {
		liveLog("cleanup skipped/failed (raw text delivered): %v", err)
	} else if cleaned != "" {
		liveLog("cleanup: %d → %d chars: %q", len(text), len(cleaned), cleaned)
		text = cleaned
	}

	// Save after cleanup and before delivery: a clipboard/paste failure must
	// not lose the dictation from History.
	a.saveDictationHistory(rawText, text, startedAt, duration)

	// Clipboard-only delivery (grill decision: typing retired). Use the
	// in-process GTK clipboard from Wails instead of spawning wl-copy /
	// wl-paste: wl-clipboard 2.3 creates a transient toplevel window on
	// Hyprland for its Wayland surface, which flickers focus and tiling.
	prev, err := runtime.ClipboardGetText(a.ctx)
	if err != nil {
		a.fail("clipboard read: " + err.Error())
		return
	}
	if err := runtime.ClipboardSetText(a.ctx, text); err != nil {
		a.fail("clipboard set: " + err.Error())
		return
	}

	// GRACE - non-negotiable: the finish hotkey may still be physically
	// held, and a synthetic chord under held SUPER+SHIFT fires compositor
	// binds per keystroke (that logged the user out once). 700ms lets the
	// chord release; TUNING: revisit after real use - likely can lower.
	time.Sleep(graceDuration())

	focus := a.logFocusedWindow("before paste")
	term := clipboard.IsTerminalClass(focus.Class)
	if err := clipboard.SendPasteChord(term); err != nil {
		a.fail("paste: " + err.Error() + " - transcript is on your clipboard")
		return
	}
	a.scheduleClipboardAfterlife(prev, text)

	a.setPhase(phaseDone)
	a.emit("done", map[string]string{"text": text, "pasted": "pasted"})
	liveLog("delivered ok (chord terminal=%v)", term)
	time.Sleep(650 * time.Millisecond)
	a.endSession()
}

// scheduleClipboardAfterlife restores the clipboard and scrubs the
// transcript from cliphist after a short delay, using the in-process GTK
// clipboard again (no wl-copy subprocess).
func (a *App) scheduleClipboardAfterlife(prev, transcript string) {
	go func() {
		time.Sleep(10 * time.Second)
		_ = runtime.ClipboardSetText(a.ctx, prev)
		clipboard.DeleteCliphistEntry(transcript)
	}()
}

// endSession: hide the bar, drop session state, back to idle. The process
// stays up, warm, for the next hotkey press.
func (a *App) endSession() {
	a.mu.Lock()
	a.stream = nil
	a.sess = nil
	a.busy = false
	a.phase = phaseIdle
	a.mu.Unlock()
	if a.ctx != nil {
		runtime.WindowHide(a.ctx)
		a.logFocusedWindow("after hide")
		go func() {
			time.Sleep(80 * time.Millisecond)
			a.logFocusedWindow("after hide +80ms")
		}()
	}
	a.setPhase(phaseIdle)
	liveLog("session ended, idle (bar hidden)")
}

// fail: report, surface, hide, idle.
func (a *App) fail(msg string) {
	liveLog("FAIL: %s", msg)
	a.emit("done", map[string]string{"text": "", "pasted": "false", "error": msg})
	a.notifyError(msg)
	time.Sleep(2 * time.Second)
	a.endSession()
}

// positionTopCenter sizes the bar and centers it near the top of the
// monitor the DESTINATION window lives on (the bar follows your work).
// targetAddr "" falls back to the monitor Hyprland considers current.
// Geometry comes from Hyprland IPC queries (steno/hyprland).
var barX, barY int = 100, 10 // remembered top-left; ResizeBar reuses it

func (a *App) positionTopCenter(targetAddr string) {
	const barW, barH, margin = 460, 280, 10
	mon := hyprMonitorFor(targetAddr)
	if mon == nil {
		// fallback: wails' idea of the current screen
		screens, _ := runtime.ScreenGetAll(a.ctx)
		for _, s := range screens {
			if s.IsCurrent {
				barX, barY = (s.Size.Width-barW)/2, margin
				layerResize(barW, barH, barX, barY)
				return
			}
		}
		layerResize(barW, barH, barX, barY)
		return
	}
	barX = mon.X + (mon.Width-barW)/2
	barY = mon.Y + margin
	layerResize(barW, barH, barX, barY)
}

type hyprMonitor struct {
	X, Y, Width, Height int
}

// hyprMonitorFor finds the monitor containing the target window; nil when
// Hyprland IPC or the lookup fails (headless tests, wayland mismatch).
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
	// No target: middle monitor.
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

// Probe: JS-side diagnostics land in live.log - webview console errors are
// otherwise invisible in production builds.
func (a *App) Probe(msg string) {
	liveLog("JS: %s", msg)
}

// ResizeBar grows/shrinks the overlay as the transcript wraps (the words
// "open" the window downward). Wayland allows client-side SIZE (only
// position is compositor-owned). Clamped to the pill height and a
// readable maximum; the compositor rule only pins the initial map size.
// isWayland: the layer shell is Wayland-only - on X11 the plain window
// path is correct (client geometry works there).
func isWayland() bool {
	return os.Getenv("WAYLAND_DISPLAY") != ""
}

// Quit binding (✕ button): busy → cancel the session; idle → exit.
func (a *App) Quit() {
	a.mu.Lock()
	busy := a.busy
	a.mu.Unlock()
	if busy {
		select {
		case a.cancelCh <- struct{}{}:
		default:
		}
		return
	}
	gracefulExit()
}

// gracefulExit ends the process the ONLY safe way in a Wails app: hand
// control to Wails' own SIGINT handler - it shuts GTK down on the main
// thread. Calling runtime.Quit from a background goroutine runs
// gtk_main_quit off-thread (GTK is main-thread-only) and segfaults.
func gracefulExit() {
	liveLog("graceful exit")
	_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	time.Sleep(2 * time.Second) // Wails shutdown should beat this
	os.Exit(0)
}

func (a *App) Shutdown(context.Context) {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	_ = hotkey.ClearDictationBarRule(ctx)
}

func (a *App) emit(event string, payload any) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, event, payload)
	}
}

func (a *App) notifyError(msg string) {
	_ = exec.Command("notify-send", "-u", "critical", "steno", msg).Start()
}

// liveLog appends a diagnostic line to $XDG_RUNTIME_DIR/steno/live.log.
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
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, time.Now().Format("15:04:05.000")+" "+format+"\n", args...)
}

// ── preview (design review only) ──────────────────────────────────────────

// previewSession replays a scripted fake session for eyeballing the design
// with -preview; never touches capture or the engine.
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

	emit("state", map[string]string{"phase": "finishing"})
	emit("wave", flatBars())
	time.Sleep(1400 * time.Millisecond)

	emit("state", map[string]string{"phase": "done"})
	emit("final", map[string]any{
		"text":   strings.Join(sentence, " "),
		"pasted": true,
	})
	select {} // hold for inspection; ✕ quits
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

// ── delivery helpers ──────────────────────────────────────────────────────

// rmsLevel converts an s16le PCM chunk into a 0..1 loudness level.
func rmsLevel(pcm []byte) float64 {
	n := len(pcm) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[i*2:i*2+2]))) / 32768
		sum += v * v
	}
	lvl := math.Sqrt(sum / float64(n))
	lvl = (lvl - 0.015) * 10 // noise floor + gain (Q7): speech 0.05-0.4 → 0.35-1
	if lvl < 0 {
		lvl = 0
	}
	return math.Min(1, lvl)
}

// saveDiagnosticAudio writes the recording to
// $XDG_RUNTIME_DIR/steno/last-<hhmmss>.wav (STENO_SAVE_AUDIO=1 only).
func saveDiagnosticAudio(pcm []byte) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "steno")
	_ = os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, "last-"+time.Now().Format("150405")+".wav")
	f, err := os.Create(p)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if err := audio.WriteWAV(f, pcm, 16000, 1); err != nil {
		return
	}
	liveLog("saved diagnostic audio: %s (%d bytes)", p, len(pcm))
}

// saveDictationHistory persists the final dictation through the configured
// History mode. Failures are logged and never block delivery.
func (a *App) saveDictationHistory(rawText, finalText string, startedAt time.Time, duration time.Duration) {
	cfg, err := config.Load("")
	if err != nil {
		liveLog("history config load failed (using defaults): %v", err)
		cfg = config.Defaults()
	}
	if strings.EqualFold(strings.TrimSpace(cfg.History.Mode), "off") {
		liveLog("history skipped: off")
		return
	}
	path, err := store.DefaultPath()
	if err != nil {
		liveLog("history save failed: %v", err)
		return
	}
	st, err := store.Open(path)
	if err != nil {
		liveLog("history store open failed: %v", err)
		return
	}
	defer func() { _ = st.Close() }()
	modelName := strings.TrimSpace(cfg.Asr.Dictation)
	if modelName == "" {
		modelName = "parakeet"
	}
	in := store.DictationInput{
		StartedAt:  startedAt,
		DurationMS: duration.Milliseconds(),
		Title:      history.DefaultTitle(startedAt),
		Text:       finalText,
		RawText:    rawText,
		Model:      modelName,
	}
	outcome, err := history.SaveDictation(context.Background(), st, cfg, in, history.StubCloudSaver{})
	if err != nil {
		liveLog("history save failed: %v", err)
		return
	}
	liveLog("history saved: %s (%d chars, %d ms)", outcome, len(finalText), in.DurationMS)
}

// cleanupEnabled reports whether the optional LLM cleanup pass will run,
// so the UI can show the cleaning phase before the request starts.
func cleanupEnabled() bool {
	cfg, err := config.Load("")
	return err == nil && cfg.Cleanup.Enabled
}

// cleanupText runs the optional LLM cleanup pass over the final transcript.
// Returns ("", nil) when cleanup is disabled. Secrets resolve at use time:
// the profile's key_env variable first, then the OS keyring (account
// "llm:<profile>"). Any error → caller falls back to the raw transcript.
func (a *App) cleanupText(text string) (string, error) {
	cfg, err := config.Load("")
	if err != nil {
		return "", err
	}
	if !cfg.Cleanup.Enabled {
		return "", nil
	}
	profile, ok := cfg.LLMByKey(cfg.Cleanup.Profile)
	if !ok {
		return "", fmt.Errorf("cleanup profile %q not configured (open steno settings)", cfg.Cleanup.Profile)
	}
	key := ""
	source := ""
	if profile.KeyEnv != "" {
		if v := os.Getenv(profile.KeyEnv); v != "" {
			key, source = v, "env:"+profile.KeyEnv
		}
	}
	if key == "" {
		if v, kerr := secrets.Get("llm:" + profile.Name); kerr == nil && v != "" {
			key, source = v, "keyring"
		}
	}
	if key == "" {
		return "", fmt.Errorf("no API key for profile %q (set it in steno settings)", profile.Name)
	}
	liveLog("cleanup via %s model %s (profile %s, key from %s)", profile.URL, profile.Model, profile.Name, source)
	// Long dictations can take minutes to clean up at the endpoint (the UI
	// shows "cleaning up" meanwhile). Give cleanup a generous 10 minute cap.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := llm.CleanWithStyle(ctx, profile.URL, profile.Model, key, cfg.Cleanup.Style, text)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}
