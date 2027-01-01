// Package bar owns the resident dictation-bar controller: audio capture,
// live preview, cleanup, history, delivery and the livecontrol socket.
//
// It is intentionally Wails-free so the resident bar can run behind either
// the legacy Wails window or the standalone GTK layer-shell UI.
package bar

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"steno"
	"steno/audio"
	"steno/config"
	"steno/dictionary"
	"steno/history"
	"steno/internal/clipboard"
	"steno/internal/engines"
	"steno/internal/hotkey"
	"steno/live"
	"steno/livecontrol"
	"steno/llm"
	"steno/model"
	"steno/platform"
	"steno/runtimedir"
	"steno/secrets"
	"steno/store"
)

// Options configure the resident bar.
type Options struct {
	Preview   bool
	Device    string
	ModelPath string
	Language  string
}

// UI is the window/frontend contract the controller drives. Implementations
// exist for the Wails overlay now and the standalone GTK bar later.
type UI interface {
	Emit(event string, payload any)
	Show()
	Hide()
	ResizeBar(height int)
	ClipboardGet() (string, error)
	ClipboardSet(text string) error
	FocusedWindow() (class, addr string, err error)
	FocusWindow(addr string) error
	NotifyError(msg string)
	ResetBarPosition()
	Exit()
}

type captureStream interface {
	ReadChunk(p []byte) (int, error)
	Stop() ([]byte, error)
}

type phase string

const (
	phaseIdle      phase = "idle"
	phaseLoading   phase = "loading"
	phaseRecording phase = "recording"
	phaseFinishing phase = "finishing"
	phaseCleaning  phase = "cleaning"
	phaseDone      phase = "done"
)

const defaultDictationCleanupTimeout = 30 * time.Second

var errCleanupCancelled = errors.New("cleanup cancelled")

// Controller is the resident bar state machine. One Controller serves many
// dictation sessions for the lifetime of the process.
type Controller struct {
	opts Options
	ui   UI

	initOnce   sync.Once
	finalizing atomic.Bool

	mu             sync.Mutex
	busy           bool
	phase          phase
	cleanupTimeout time.Duration
	eng            steno.Engine
	tx             steno.Transcriber
	stream         captureStream
	sess           *live.Session
	streamSess     steno.StreamSession
	start          time.Time

	finishCh chan struct{}
	cancelCh chan struct{}

	holdMu          sync.Mutex
	holdPressAt     time.Time
	holdHandsFree   bool
	holdFinishArmed bool

	// Test seams: production defaults are wired in New.
	buildEngine           func() (steno.Engine, error)
	bindEscape            func(context.Context, string, func()) (hotkey.Binding, error)
	startStream           func(context.Context, audio.Options) (captureStream, error)
	sendPasteChord        func(terminal bool) error
	isTerminal            func(class string) bool
	deleteCliphistEntry   func(text string)
	sleepFn               func(time.Duration)
	graceFn               func() time.Duration
	clipboardAfterlifeTTL time.Duration
	doneHold              time.Duration
	emptyHold             time.Duration
	failHold              time.Duration
	hideBeforePasteHold   time.Duration
	focusRestoreDelays    []time.Duration
	hideLogDelay          time.Duration
}

func init() {
	audio.Debugf = Logf
}

// New creates a controller bound to one UI implementation.
func New(opts Options, ui UI) *Controller {
	c := &Controller{
		opts:                  opts,
		ui:                    ui,
		sleepFn:               time.Sleep,
		graceFn:               graceDuration,
		sendPasteChord:        clipboard.SendPasteChord,
		isTerminal:            clipboard.IsTerminalClass,
		deleteCliphistEntry:   clipboard.DeleteCliphistEntry,
		clipboardAfterlifeTTL: 10 * time.Second,
		doneHold:              650 * time.Millisecond,
		emptyHold:             900 * time.Millisecond,
		failHold:              2 * time.Second,
		hideBeforePasteHold:   120 * time.Millisecond,
		focusRestoreDelays:    []time.Duration{50 * time.Millisecond, 150 * time.Millisecond},
		hideLogDelay:          80 * time.Millisecond,
		cleanupTimeout:        defaultDictationCleanupTimeout,
	}
	c.buildEngine = c.defaultBuildEngine
	c.bindEscape = func(ctx context.Context, command string, onTrigger func()) (hotkey.Binding, error) {
		return hotkey.BindEscape(ctx, command, onTrigger)
	}
	c.startStream = func(ctx context.Context, opts audio.Options) (captureStream, error) {
		return audio.StartStream(ctx, opts)
	}
	return c
}

// init loads resident options and prepares channels. Called by Start and by
// controller tests.
func (c *Controller) init() {
	c.initOnce.Do(func() {
		c.phase = phaseIdle
		c.finishCh = make(chan struct{}, 1)
		c.cancelCh = make(chan struct{}, 4)

		cfg, cfgErr := config.Load("")
		if cfgErr != nil {
			Logf("config load failed (using defaults): %v", cfgErr)
			cfg = config.Defaults()
		}
		if c.opts.Language == "" {
			c.opts.Language = cfg.Language
		}
		if c.opts.ModelPath == "" {
			resolved, rerr := model.ResolveConfig(cfg)
			if rerr != nil {
				Logf("model selection failed (%v), using legacy path", rerr)
				c.opts.ModelPath = cfg.Asr.ParakeetModelPath
				if c.opts.ModelPath == "" {
					c.opts.ModelPath = config.DefaultParakeetModelPath()
				}
				c.opts.ModelPath = model.Resolve(c.opts.ModelPath)
				Logf("model: %s", c.opts.ModelPath)
			} else {
				c.opts.ModelPath = resolved.Path
				Logf("model: %s (%s, auto=%v legacyFallback=%v)", c.opts.ModelPath, resolved.Entry.ID, resolved.Auto, resolved.LegacyFallback)
			}
		} else {
			c.opts.ModelPath = model.Resolve(c.opts.ModelPath)
			Logf("model override: %s", c.opts.ModelPath)
		}
	})
}

// Start begins resident mode: warm the model and own the livecontrol
// socket. The UI is responsible for any window-rule setup before this call.
func (c *Controller) Start() {
	c.init()
	go c.preloadEngine()
	go func() {
		stop, owner := livecontrol.ListenLive(c.HandleCommand)
		if !owner {
			Logf("another resident overlay owns %s - exiting", livecontrol.LiveSocketPath())
			c.ui.Exit()
			return
		}
		Logf("resident overlay up, serving %s", livecontrol.LiveSocketPath())
		_ = stop
		select {}
	}()
	// Apply the idle visibility policy once the UI loop is running. The
	// default keeps the bar hidden until dictation starts.
	go func() {
		time.Sleep(120 * time.Millisecond)
		c.syncIdleBarVisibility()
	}()
}

func barKeepVisibleWhenIdle() bool {
	cfg, err := config.Load("")
	return err == nil && cfg.Dictation.KeepBarVisibleWhenIdle
}

func (c *Controller) syncIdleBarVisibility() {
	if c.ui == nil {
		return
	}
	c.mu.Lock()
	busy := c.busy
	c.mu.Unlock()
	if busy {
		return
	}
	if !barKeepVisibleWhenIdle() {
		c.ui.Hide()
		return
	}
	Logf("idle bar visible by setting")
	c.ui.Show()
}

func (c *Controller) defaultBuildEngine() (steno.Engine, error) {
	cfg, err := config.Load("")
	if err != nil {
		cfg = config.Defaults()
	}
	if c.opts.Language != "" {
		cfg.Language = c.opts.Language
	}
	if c.opts.ModelPath != "" {
		return engines.BuildDictationASRPath(cfg, c.opts.ModelPath)
	}
	return engines.BuildDictationASR(cfg)
}

func logEngineBackend(eng steno.Engine) {
	if b, ok := eng.(interface{ Backend() string }); ok && b.Backend() != "" {
		Logf("engine backend: %s", b.Backend())
	} else {
		Logf("engine backend: cpu (in-process)")
	}
}

// preloadEngine loads the model once; sessions reuse it.
func (c *Controller) preloadEngine() {
	eng, err := c.buildEngine()
	if err != nil {
		Logf("engine build failed (sessions will retry): %v", err)
		return
	}
	c.mu.Lock()
	c.eng = eng
	c.mu.Unlock()
	tx, err := eng.Load(context.Background())
	if err != nil {
		Logf("engine preload failed (sessions will retry): %v", err)
		return
	}
	logEngineBackend(eng)
	c.mu.Lock()
	c.tx = tx
	c.mu.Unlock()
	Logf("engine preloaded, idle and hidden")
}

// HandleCommand dispatches livecontrol socket commands. Runs on socket
// goroutines; only channel sends and state flips happen here.
func (c *Controller) HandleCommand(cmd livecontrol.Cmd) map[string]any {
	switch cmd.Cmd {
	case "start":
		c.mu.Lock()
		busy := c.busy
		c.mu.Unlock()
		if busy {
			return map[string]any{"ok": false, "error": "already recording"}
		}
		go c.startSession(cmd.Device)
		return nil
	case "finish":
		c.mu.Lock()
		busy := c.busy
		c.mu.Unlock()
		if !busy {
			return map[string]any{"ok": false, "error": "not recording"}
		}
		c.signalFinish()
		return nil
	case "toggle":
		c.mu.Lock()
		busy := c.busy
		c.mu.Unlock()
		if busy {
			c.signalFinish()
		} else {
			go c.startSession("")
		}
		return nil
	case "press":
		return c.holdPress()
	case "release":
		return c.holdRelease()
	case "cancel":
		select {
		case c.cancelCh <- struct{}{}:
		default:
		}
		return nil
	case "resize":
		h := cmd.H
		if h < 54 {
			h = 54
		}
		c.ui.ResizeBar(h)
		return nil
	case "theme":
		if setter, ok := c.ui.(interface{ SetTheme(string) }); ok {
			setter.SetTheme(cmd.Theme)
		}
		return nil
	case "reset-position":
		c.ui.ResetBarPosition()
		return nil
	case "refresh-bar":
		go c.syncIdleBarVisibility()
		return nil
	case "status":
		c.mu.Lock()
		defer c.mu.Unlock()
		return map[string]any{"busy": c.busy, "phase": string(c.phase)}
	case "quit":
		c.ui.Exit()
		return nil
	}
	return map[string]any{"ok": false, "error": "unknown command " + cmd.Cmd}
}

// holdTapThreshold separates a hands-free tap from a hold: a release
// within this window keeps recording, a longer hold finalizes.
const holdTapThreshold = 250 * time.Millisecond

// holdPress handles hold-to-talk key down: start a session, or arm the
// finish for an already hands-free session.
func (c *Controller) holdPress() map[string]any {
	c.mu.Lock()
	busy := c.busy
	c.mu.Unlock()
	now := time.Now()
	c.holdMu.Lock()
	if busy && c.holdHandsFree {
		c.holdFinishArmed = true
		c.holdMu.Unlock()
		return nil
	}
	c.holdPressAt = now
	c.holdHandsFree = false
	c.holdFinishArmed = false
	c.holdMu.Unlock()
	if busy {
		return nil
	}
	go c.startSession("")
	return nil
}

// holdRelease handles hold-to-talk key up: a hold finalizes, a quick tap
// switches the running session to hands-free, and arming from a tap ends
// the hands-free session.
func (c *Controller) holdRelease() map[string]any {
	now := time.Now()
	c.holdMu.Lock()
	pressAt := c.holdPressAt
	armed := c.holdFinishArmed
	c.holdMu.Unlock()
	if pressAt.IsZero() && !armed {
		return nil
	}
	c.mu.Lock()
	busy := c.busy
	c.mu.Unlock()
	if !busy {
		if !pressAt.IsZero() && now.Sub(pressAt) < holdTapThreshold {
			// The session is still starting: a quick tap keeps it
			// running hands-free once capture begins.
			c.holdMu.Lock()
			c.holdHandsFree = true
			c.holdPressAt = time.Time{}
			c.holdMu.Unlock()
		} else if !pressAt.IsZero() {
			// Held past the threshold but capture has not started yet:
			// signal finish now, the buffered channel is consumed as
			// soon as the session begins.
			c.holdMu.Lock()
			c.holdPressAt = time.Time{}
			c.holdMu.Unlock()
			c.signalFinish()
		}
		return nil
	}
	if armed || now.Sub(pressAt) >= holdTapThreshold {
		c.holdMu.Lock()
		c.holdPressAt = time.Time{}
		c.holdHandsFree = false
		c.holdFinishArmed = false
		c.holdMu.Unlock()
		c.signalFinish()
		return nil
	}
	// Quick tap on a running session: hands-free until armed to finish.
	c.holdMu.Lock()
	c.holdHandsFree = true
	c.holdMu.Unlock()
	return nil
}

func (c *Controller) signalFinish() {
	select {
	case c.finishCh <- struct{}{}:
	default:
	}
}

func (c *Controller) setPhase(p phase) {
	c.mu.Lock()
	c.phase = p
	c.mu.Unlock()
	c.emit("state", map[string]string{"phase": string(p)})
}

func (c *Controller) emit(event string, payload any) {
	if c.ui != nil {
		c.ui.Emit(event, payload)
	}
}

func (c *Controller) sleep(d time.Duration) {
	if c.sleepFn != nil {
		c.sleepFn(d)
		return
	}
	time.Sleep(d)
}

// Quit handles the bar close button: cancel an active session, otherwise
// hide the bar. The resident process and hotkey stay alive; only the
// dashboard resident switch (the quit socket command) stops the bar.
func (c *Controller) Quit() {
	c.mu.Lock()
	busy := c.busy
	c.mu.Unlock()
	Logf("bar close requested (busy=%v)", busy)
	if busy {
		select {
		case c.cancelCh <- struct{}{}:
		default:
		}
		return
	}
	if c.ui != nil {
		c.ui.Hide()
	}
}

// Shutdown releases long-lived input resources.
func (c *Controller) Shutdown() {
	clipboard.Close()
}

// graceDuration is the pause between finish and paste chord. Read per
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

// vadSensitivity reads the VAD threshold multiplier from config.
func vadSensitivity() float64 {
	if cfg, err := config.Load(""); err == nil && cfg.Asr.VadSensitivity > 0 {
		return cfg.Asr.VadSensitivity
	}
	return 2.2
}

// finalizeMode reads the stop-time decode mode from config: batch
// re-decodes the whole recording with full context (default), stream
// reuses the live preview text and decodes only the tail.
func finalizeMode() string {
	if cfg, err := config.Load(""); err == nil {
		return cfg.Asr.Finalize
	}
	return "batch"
}

// escapeCancelCommand is the command bound to bare Escape while dictation
// is recording on Hyprland. Inside Flatpak the host has no steno binary, so
// the bind runs the Flatpak CLI cancel subcommand instead.
func escapeCancelCommand() string {
	if id := os.Getenv("FLATPAK_ID"); id != "" {
		return "flatpak run --command=steno " + id + " cancel"
	}
	if sib := platform.SiblingBinary("steno"); sib != "" {
		if _, err := os.Stat(sib); err == nil {
			return sib + " cancel"
		}
	}
	return "steno cancel"
}

// Logf appends a diagnostic line to live.log in the runtime directory.
func Logf(format string, args ...any) {
	dir := runtimedir.Dir()
	_ = os.MkdirAll(dir, 0o700)
	f, err := os.OpenFile(filepath.Join(dir, "live.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, time.Now().Format("15:04:05.000")+" "+format+"\n", args...)
}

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
	lvl = (lvl - 0.015) * 10
	if lvl < 0 {
		lvl = 0
	}
	return math.Min(1, lvl)
}

// saveDiagnosticAudio writes the recording to last-<hhmmss>.wav in the
// runtime directory (STENO_SAVE_AUDIO=1 only).
func saveDiagnosticAudio(pcm []byte) {
	dir := runtimedir.Dir()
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
	Logf("saved diagnostic audio: %s (%d bytes)", p, len(pcm))
}

// saveDictationHistory persists the final dictation through configured
// History mode. Failures are logged and never block delivery.
func saveDictationHistory(rawText, finalText string, startedAt time.Time, duration time.Duration) {
	cfg, err := config.Load("")
	if err != nil {
		Logf("history config load failed (using defaults): %v", err)
		cfg = config.Defaults()
	}
	if strings.EqualFold(strings.TrimSpace(cfg.History.Mode), "off") {
		Logf("history skipped: off")
		return
	}
	path, err := store.DefaultPath()
	if err != nil {
		Logf("history save failed: %v", err)
		return
	}
	st, err := store.Open(path)
	if err != nil {
		Logf("history store open failed: %v", err)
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
		Logf("history save failed: %v", err)
		return
	}
	Logf("history saved: %s (%d chars, %d ms)", outcome, len(finalText), in.DurationMS)
}

func cleanupEnabled() bool {
	cfg, err := config.Load("")
	if err != nil {
		Logf("cleanup config load failed: %v", err)
		return false
	}
	return cfg.Cleanup.Enabled
}

func cleanupText(ctx context.Context, text string) (string, error) {
	cfg, err := config.Load("")
	if err != nil {
		return "", fmt.Errorf("cleanup config: %w", err)
	}
	if !cfg.Cleanup.Enabled {
		return "", nil
	}
	name := strings.TrimSpace(cfg.Cleanup.Profile)
	if name == "" {
		return "", fmt.Errorf("cleanup not configured (open Settings > AI cleanup)")
	}
	profile, ok := cfg.LLMByKey(name)
	if !ok {
		return "", fmt.Errorf("cleanup profile %q not configured (open Settings > AI cleanup)", name)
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
	if key == "" && profile.KeyRequired() {
		return "", fmt.Errorf("no API key for profile %q (open Settings > AI cleanup)", profile.Name)
	}
	Logf("cleanup via %s model %s (profile %s, key from %s)", profile.URL, profile.Model, profile.Name, source)
	if cfg.Cleanup.SummarizeBullets {
		Logf("cleanup summary: bullets")
	}
	out, err := llm.CleanWithOptions(ctx, llm.CleanOptions{
		BaseURL:          profile.URL,
		Model:            profile.Model,
		APIKey:           key,
		Headers:          profile.Headers,
		Style:            cfg.Cleanup.Style,
		SummarizeBullets: cfg.Cleanup.SummarizeBullets,
		DictionaryPrompt: dictionary.Prompt(cfg.Dictionary),
	}, text)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// cleanupTranscript runs one bounded, cancellable cleanup pass. A timeout,
// cancellation or provider error returns an error so the session can deliver
// the raw transcript and tell the user what happened.
func (c *Controller) cleanupTranscript(text string) (string, error) {
	timeout := c.cleanupTimeout
	if timeout <= 0 {
		timeout = defaultDictationCleanupTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := cleanupText(ctx, text)
		done <- result{out: out, err: err}
	}()
	Logf("cleanup start (timeout %s)", timeout)
	select {
	case r := <-done:
		if r.err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("cleanup timed out after %s: %w", timeout, context.DeadlineExceeded)
		}
		return r.out, r.err
	case <-c.cancelCh:
		cancel()
		return "", errCleanupCancelled
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("cleanup timed out after %s: %w", timeout, context.DeadlineExceeded)
		}
		return "", ctx.Err()
	}
}

// applyDictionary applies deterministic personal dictionary corrections to
// the delivered text. The raw transcript saved for History stays untouched.
func applyDictionary(text string) string {
	cfg, err := config.Load("")
	if err != nil {
		return text
	}
	return dictionary.Replace(text, cfg.Dictionary)
}
