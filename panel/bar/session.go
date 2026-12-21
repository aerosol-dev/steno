package bar

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"steno/audio"
	"steno/live"
	"steno/platform"
)

// startSession runs one full dictation lifecycle on its own goroutine.
// Capture begins immediately; the UI is shown after capture is live.
func (c *Controller) startSession(device string) {
	t0 := time.Now()
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return
	}
	c.busy = true
	select {
	case <-c.finishCh:
	default:
	}
	c.mu.Unlock()

	c.mu.Lock()
	tx := c.tx
	c.mu.Unlock()
	if tx == nil {
		Logf("preloaded engine missing - loading inline")
		c.setPhase(phaseLoading)
		c.mu.Lock()
		eng := c.eng
		c.mu.Unlock()
		if eng == nil {
			built, berr := c.buildEngine()
			if berr != nil {
				c.fail("engine: " + berr.Error())
				return
			}
			eng = built
			c.mu.Lock()
			c.eng = eng
			c.mu.Unlock()
		}
		loaded, err := eng.Load(context.Background())
		if err != nil {
			c.fail("engine: " + err.Error())
			return
		}
		c.mu.Lock()
		c.tx = loaded
		c.mu.Unlock()
		tx = loaded
	}

	device2 := device
	if device2 == "" {
		device2 = c.opts.Device
	}
	stream, err := c.startStream(context.Background(), audio.Options{Device: device2})
	if err != nil {
		Logf("FAIL capture: %v", err)
		c.fail("capture: " + err.Error())
		return
	}

	if c.ui != nil {
		active := c.logFocusedWindow("before show")
		showTarget := captureFocusTarget(active)
		c.ui.Show()
		c.logFocusedWindow("after show")
		if showTarget.Address != "" {
			go c.restoreStolenFocus(showTarget)
		}
	}
	Logf("capture started (+%v)", time.Since(t0).Round(time.Millisecond))

	var pendingMu sync.Mutex
	var pending [][]byte
	var sess *live.Session
	var fedBytes atomic.Int64
	feedDone := make(chan struct{})

	go func() {
		defer close(feedDone)
		chunk := make([]byte, 8192)
		var lastLevel time.Time
		for {
			n, err := stream.ReadChunk(chunk)
			if n > 0 {
				data := bytes.Clone(chunk[:n])
				pendingMu.Lock()
				if sess != nil {
					sess.Feed(data)
				} else {
					pending = append(pending, data)
				}
				pendingMu.Unlock()
				fedBytes.Add(int64(n))
				if now := time.Now(); now.Sub(lastLevel) >= 40*time.Millisecond {
					lastLevel = now
					c.emit("level", rmsLevel(chunk[:n]))
				}
			}
			if err != nil {
				return
			}
		}
	}()

	var firstTick atomic.Bool
	tickLog := os.Getenv("STENO_TICK_LOG") != "0"
	liveSess, err := live.Start(tx, 16000, live.Callbacks{
		FloorMult: vadSensitivity(),
		OnUpdate: func(snapshot string) {
			if firstTick.CompareAndSwap(false, true) {
				Logf("first live update at +%v: %q", time.Since(t0).Round(time.Millisecond), snapshot)
			} else if tickLog {
				Logf("tick +%v: %q", time.Since(t0).Round(time.Millisecond), snapshot)
			}
			c.emit("live", snapshot)
		},
	})
	if err != nil {
		c.fail("live: " + err.Error())
		return
	}
	pendingMu.Lock()
	drained := 0
	for _, chunk := range pending {
		liveSess.Feed(chunk)
		drained += len(chunk)
	}
	pending = nil
	sess = liveSess
	pendingMu.Unlock()

	c.mu.Lock()
	c.sess = sess
	c.stream = stream
	c.start = time.Now()
	startedAt := c.start
	c.mu.Unlock()
	c.setPhase(phaseRecording)
	Logf("live session ready, drained %d buffered bytes (+%v)", drained, time.Since(t0).Round(time.Millisecond))

	go func() {
		t := time.NewTicker(400 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			c.mu.Lock()
			busy := c.busy && c.phase == phaseRecording
			st := c.start
			c.mu.Unlock()
			if !busy {
				return
			}
			c.emit("elapsed", int(time.Since(st).Seconds()))
		}
	}()

	var cancelled bool
	select {
	case <-c.finishCh:
	case <-c.cancelCh:
		cancelled = true
	}

	if cancelled {
		Logf("cancelled - discarding")
		_, _ = stream.Stop()
		c.endSession()
		return
	}
	c.setPhase(phaseFinishing)
	duration := time.Since(startedAt)
	Logf("finish signal, recording lasted %v, %d bytes fed", duration.Round(time.Millisecond), fedBytes.Load())

	if _, err = stream.Stop(); err != nil {
		c.fail("capture stop: " + err.Error())
		return
	}
	<-feedDone

	if os.Getenv("STENO_SAVE_AUDIO") != "" {
		saveDiagnosticAudio(sess.PCM())
	}

	text := sess.Stop()
	c.finalText(text, startedAt, duration)
}

// finalText delivers the transcript, shows done, hides the bar and returns
// to idle.
func (c *Controller) finalText(text string, startedAt time.Time, duration time.Duration) {
	if !c.finalizing.CompareAndSwap(false, true) {
		return
	}
	defer c.finalizing.Store(false)

	text = strings.TrimSpace(text)
	Logf("final transcript: %d chars: %q", len(text), text)
	if text == "" {
		if c.ui != nil {
			c.ui.NotifyError("nothing heard - recording discarded")
		}
		c.sleep(c.emptyHold)
		c.endSession()
		return
	}

	c.emit("live", text)
	rawText := text

	if cleanupEnabled() {
		c.setPhase(phaseCleaning)
	}
	if cleaned, err := cleanupText(text); err != nil {
		Logf("cleanup skipped/failed (raw text delivered): %v", err)
	} else if cleaned != "" {
		Logf("cleanup: %d -> %d chars: %q", len(text), len(cleaned), cleaned)
		text = cleaned
	}
	if corrected := applyDictionary(text); corrected != text {
		Logf("dictionary applied")
		text = corrected
	}

	saveDictationHistory(rawText, text, startedAt, duration)

	if c.ui == nil {
		c.endSession()
		return
	}
	prev, err := c.ui.ClipboardGet()
	if err != nil {
		c.fail("clipboard read: " + err.Error())
		return
	}
	if err := c.ui.ClipboardSet(text); err != nil {
		c.fail("clipboard set: " + err.Error())
		return
	}

	// On non-Hyprland desktops the bar may take focus when it maps. Hide it
	// before the paste chord so the compositor restores focus to the
	// destination first. Hyprland keeps the plain fallback unfocused without
	// click-through via its window rule, and layer-shell uses keyboard NONE.
	if env := platform.Detect(); env.Desktop != "Hyprland" {
		c.ui.Hide()
		Logf("bar hidden before paste (non-Hyprland focus handback)")
		c.sleep(c.hideBeforePasteHold)
	}

	c.sleep(c.graceFn())

	focus := c.logFocusedWindow("before paste")
	term := c.isTerminal(focus.Class)
	if err := c.sendPasteChord(term); err != nil {
		c.fail("paste: " + err.Error() + " - transcript is on your clipboard")
		return
	}
	c.scheduleClipboardAfterlife(prev, text)

	c.setPhase(phaseDone)
	c.emit("done", map[string]string{"text": text, "pasted": "pasted"})
	Logf("delivered ok (chord terminal=%v)", term)
	c.sleep(c.doneHold)
	c.endSession()
}

func (c *Controller) scheduleClipboardAfterlife(prev, transcript string) {
	go func() {
		c.sleep(c.clipboardAfterlifeTTL)
		if c.ui != nil {
			_ = c.ui.ClipboardSet(prev)
		}
		if c.deleteCliphistEntry != nil {
			c.deleteCliphistEntry(transcript)
		}
	}()
}

func (c *Controller) endSession() {
	c.mu.Lock()
	c.stream = nil
	c.sess = nil
	c.busy = false
	c.phase = phaseIdle
	c.mu.Unlock()
	if c.ui != nil {
		c.ui.Hide()
		c.logFocusedWindow("after hide")
		go func() {
			c.sleep(c.hideLogDelay)
			c.logFocusedWindow("after hide +80ms")
		}()
	}
	c.setPhase(phaseIdle)
	Logf("session ended, idle (bar hidden)")
}

func (c *Controller) fail(msg string) {
	Logf("FAIL: %s", msg)
	c.emit("done", map[string]string{"text": "", "pasted": "false", "error": msg})
	if c.ui != nil {
		c.ui.NotifyError(msg)
	}
	c.sleep(c.failHold)
	c.endSession()
}
